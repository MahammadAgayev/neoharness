package luaapi

import (
	"fmt"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// Names are the functions of the neoharness table; "keymap.set" is set in
// the keymap table. The server, the TUI and the settings reader all build the
// table from this list, so init.lua finds the same names in each.
var Names = []string{
	"action", "bind", "call", "invoke", "cmd", "defer", "exec", "hl", "log", "notify", "on", "system", "unbind",
	"keymap.set", "keymap.del",
	"ui.notify", "ui.select",
	"use", "plugins.clear",
	"state.get", "state.set", "after", "every",
	"session.ask", "session.list", "session.view", "session.events", "session.open", "session.send", "session.stop", "session.resolve", "session.reopen",
	"ui.widget",
	"ui.open", "ui.redraw", "ui.pick", "ui.input",
	"prompt", "tool",
	"board", "journal",
}

// Noop does nothing: a side that does not run a function gives it this, or a
// function that says where it runs.
func Noop(*lua.LState) int { return 0 }

// Table makes the neoharness table, sets it as the global neoharness, and
// gives the state its modules (see Modules). run holds the functions this
// side runs, by name in Names; every other name gets other(name). The table
// also has o, the options, and json.
func Table(L *lua.LState, run map[string]lua.LGFunction, other func(name string) lua.LGFunction, set func(module, key string, v lua.LValue)) *lua.LTable {
	for name := range run {
		if !slices.Contains(Names, name) {
			panic(fmt.Sprintf("luaapi: %q is not in Names", name))
		}
	}
	nh := L.NewTable()
	L.SetField(nh, "o", L.NewTable())
	L.SetField(nh, "json", JSON(L))
	for _, name := range Names {
		t := nh
		key := name
		if sub, k, ok := strings.Cut(name, "."); ok {
			if t, ok = L.GetField(nh, sub).(*lua.LTable); !ok {
				t = L.NewTable()
				L.SetField(nh, sub, t)
			}
			key = k
		}
		fn := run[name]
		if fn == nil {
			fn = other(name)
		}
		L.SetField(t, key, L.NewFunction(fn))
	}
	L.SetGlobal("neoharness", nh)
	Modules(L, nh, set)
	return nh
}
