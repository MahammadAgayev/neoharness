// Package luaapi is the Lua side that the server and the TUI share: the
// neoharness table that init.lua sees, its modules, and how values cross
// between Lua and Go. Each side runs the same init.lua in its own Lua state
// and gives the functions it runs; the others do nothing there, or fail when
// called at the wrong time.
package luaapi

import (
	_ "embed"
	"encoding/json"

	lua "github.com/yuin/gopher-lua"
)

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

// JSON is the neoharness.json table: encode and decode.
func JSON(L *lua.LState) *lua.LTable {
	js := L.NewTable()
	L.SetField(js, "encode", L.NewFunction(func(l *lua.LState) int {
		b, err := json.Marshal(ToGo(l.Get(1)))
		if err != nil {
			l.RaiseError("%v", err)
		}
		l.Push(lua.LString(b))
		return 1
	}))
	L.SetField(js, "decode", L.NewFunction(func(l *lua.LState) int {
		var x any
		if err := json.Unmarshal([]byte(l.CheckString(1)), &x); err != nil {
			l.RaiseError("%v", err)
		}
		l.Push(ToLua(l, x))
		return 1
	}))
	return js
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
