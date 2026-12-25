package script

import (
	"encoding/json"

	lua "github.com/yuin/gopher-lua"
)

// toGo turns a Lua value into what encoding/json makes: a table with keys 1
// to n is a list, any other table a map.
func toGo(v lua.LValue) any {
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
				list = append(list, toGo(v.RawGetInt(i)))
			}
			return list
		}
		m := map[string]any{}
		v.ForEach(func(k, x lua.LValue) { m[k.String()] = toGo(x) })
		return m
	}
	return nil
}

// toLua turns a Go value into Lua through JSON, so a struct reads as its
// JSON fields.
func toLua(L *lua.LState, v any) lua.LValue {
	b, err := json.Marshal(v)
	if err != nil {
		return lua.LNil
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return lua.LNil
	}
	return plain(L, x)
}

func plain(L *lua.LState, x any) lua.LValue {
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
			t.Append(plain(L, e))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			t.RawSetString(k, plain(L, e))
		}
		return t
	}
	return lua.LNil
}
