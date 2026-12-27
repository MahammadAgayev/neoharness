// Package luaapi is the Lua side that the server shares with its tools: the
// neoharness table that init.lua sees, its modules, and how values cross
// between Lua and Go. The server runs init.lua and gives the functions it
// runs; a reader of the settings gives none, so the other names do nothing.
// What a config adds to a TUI is recorded as data (Recorder), for the TUI.
package luaapi

import (
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// Encode converts plugin data without following cycles or accepting Lua objects.
func Encode(v lua.LValue) ([]byte, error) {
	budget := 8192
	var visit func(lua.LValue, int) error
	visit = func(v lua.LValue, depth int) error {
		budget--
		if depth > 32 || budget < 0 {
			return errors.New("Lua data is too large or nested")
		}
		switch x := v.(type) {
		case lua.LBool, lua.LNumber, lua.LString:
			return nil
		case *lua.LTable:
			var err error
			n := x.Len()
			x.ForEach(func(k, v lua.LValue) {
				if err != nil {
					return
				}
				if n == 0 {
					if k.Type() != lua.LTString {
						err = errors.New("Lua data object keys must be strings")
						return
					}
				} else if index, ok := k.(lua.LNumber); !ok || index < 1 || index > lua.LNumber(n) || lua.LNumber(int(index)) != index {
					err = errors.New("Lua data arrays cannot also have named keys")
					return
				}
				err = visit(v, depth+1)
			})
			return err
		default:
			if v != lua.LNil {
				return errors.New("Lua data must be JSON values")
			}
			return nil
		}
	}
	if err := visit(v, 0); err != nil {
		return nil, err
	}
	return json.Marshal(ToGo(v))
}

// Defaults is defaults.lua: every default map, color and setting. The server
// and the TUI run it before init.lua.
//
//go:embed defaults.lua
var Defaults string

// ToGo turns a Lua value into what encoding/json makes: a table with keys 1
// to n is a list, any other table a map.
func ToGo(v lua.LValue) any {
	switch v := v.(type) {
	case lua.LBool:
		return bool(v)
	case lua.LNumber:
		return float64(v)
	case lua.LString:
		return string(v)
	case *lua.LTable:
		if n := v.Len(); n > 0 {
			list := make([]any, 0, n)
			for i := 1; i <= n; i++ {
				list = append(list, ToGo(v.RawGetInt(i)))
			}
			return list
		}
		m := map[string]any{}
		v.ForEach(func(k, x lua.LValue) { m[k.String()] = ToGo(x) })
		return m
	}
	return nil
}

// ToLua turns a value of the kinds encoding/json makes into Lua.
func ToLua(L *lua.LState, x any) lua.LValue {
	switch x := x.(type) {
	case bool:
		return lua.LBool(x)
	case float64:
		return lua.LNumber(x)
	case string:
		return lua.LString(x)
	case []any:
		t := L.NewTable()
		for _, e := range x {
			t.Append(ToLua(L, e))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			t.RawSetString(k, ToLua(L, e))
		}
		return t
	}
	return lua.LNil
}

// ViaJSON turns any Go value into Lua through JSON, so a struct reads as its
// JSON fields.
func ViaJSON(L *lua.LState, v any) lua.LValue {
	b, err := json.Marshal(v)
	if err != nil {
		return lua.LNil
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return lua.LNil
	}
	return ToLua(L, x)
}

// SessionFields adds the Lua names for fields the wire API spells differently.
func SessionFields(v lua.LValue) {
	if view, ok := v.(*lua.LTable); ok {
		view.RawSetString("project", view.RawGetString("workspace"))
		view.RawSetString("context_window", view.RawGetString("contextWindow"))
		view.RawSetString("context_budget", view.RawGetString("contextBudget"))
		view.RawSetString("model_context_window", view.RawGetString("modelContextWindow"))
		view.RawSetString("updated_at", view.RawGetString("updatedAt"))
	}
}

func ActionResult(name string, v lua.LValue) lua.LValue {
	switch name {
	case "session.view", "session.open":
		SessionFields(v)
	case "session.list":
		if list, ok := v.(*lua.LTable); ok {
			for i := 1; i <= list.Len(); i++ {
				SessionFields(list.RawGetInt(i))
			}
		}
	}
	return v
}

// JSON is the neoharness.json table: encode and decode.
func JSON(L *lua.LState) *lua.LTable {
	js := L.NewTable()
	L.SetField(js, "encode", L.NewFunction(func(l *lua.LState) int {
		b, err := Encode(l.Get(1))
		if err != nil {
			return Failure(l, err)
		}
		l.Push(lua.LString(b))
		return 1
	}))
	L.SetField(js, "decode", L.NewFunction(func(l *lua.LState) int {
		var x any
		s, ok := l.Get(1).(lua.LString)
		if !ok {
			return Failure(l, errors.New("json.decode needs a string"))
		}
		if err := json.Unmarshal([]byte(s), &x); err != nil {
			return Failure(l, err)
		}
		l.Push(ToLua(l, x))
		return 1
	}))
	return js
}

func Failure(l *lua.LState, err error) int {
	l.Push(lua.LNil)
	l.Push(lua.LString(err.Error()))
	return 2
}

func Result(v lua.LValue) (any, error) {
	raw, err := Encode(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(raw, &out)
	return out, err
}

func Args(v lua.LValue) (map[string]any, error) {
	if v == lua.LNil {
		return map[string]any{}, nil
	}
	out, err := Result(v)
	if err != nil {
		return nil, err
	}
	args, ok := out.(map[string]any)
	if !ok {
		return nil, errors.New("arguments must be a table with named keys")
	}
	return args, nil
}

// Modules gives a Lua state the modules: require("neoharness") is nh, and
// require("neoharness.agents") the agents'. require("neoharness.claude")
// .setup(t) is agents.setup({ claude = t }), as it was before there were
// agents. Each setup call hands set only the keys it names, so init.lua
// changes what defaults.lua set. A nil set makes every setup do nothing.
func Modules(L *lua.LState, nh *lua.LTable, set func(module, key string, v lua.LValue)) {
	setup := func(name string) *lua.LFunction {
		return L.NewFunction(func(l *lua.LState) int {
			if set != nil {
				l.CheckTable(1).ForEach(func(k, v lua.LValue) { set(name, k.String(), v) })
			}
			return 0
		})
	}
	L.SetField(nh, "setup", setup("neoharness"))
	options := map[string]string{
		"leader": "leader", "prompt.marker": "prompt_marker", "windows.equal": "equalalways",
		"chat.layout": "chat_layout", "context.warn": "compactwarn",
	}
	settings := map[string]string{
		"chat.width": "textwidth", "context.compact": "auto_compact",
		"agent.sessions": "sessions",
	}
	L.SetField(nh, "set", L.NewFunction(func(l *lua.LState) int {
		key, value := l.CheckString(1), l.CheckAny(2)
		if opt := options[key]; opt != "" {
			l.SetField(l.GetField(nh, "o"), opt, value)
		} else if setting := settings[key]; setting != "" {
			if set != nil {
				set("neoharness", setting, value)
			}
		} else if name, ok := strings.CutPrefix(key, "agents."); ok && name != "" {
			l.CheckTable(2)
			if set != nil {
				set("neoharness.agents", name, value)
			}
		} else {
			l.ArgError(1, "unknown setting "+key)
		}
		return 0
	}))
	L.PreloadModule("neoharness", func(l *lua.LState) int {
		l.Push(nh)
		return 1
	})
	for _, name := range []string{"neoharness.agents", "neoharness.claude"} {
		L.PreloadModule(name, func(l *lua.LState) int {
			mod := l.NewTable()
			l.SetField(mod, "setup", setup(name))
			l.Push(mod)
			return 1
		})
	}
}
