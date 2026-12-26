package script

import (
	"fmt"
	"maps"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

// api makes the neoharness table init.lua sees in the server. The TUI's maps,
// colors and options do nothing here; the TUI runs the same file for them.
func (e *Engine) api() {
	run := map[string]lua.LGFunction{
		"action": e.luaAction,
		"call":   e.luaCall,
		"notify": func(l *lua.LState) int {
			e.log("init.lua: %s", l.CheckString(1))
			return 0
		},
	}
	maps.Copy(run, e.helpers())
	luaapi.Table(e.L, run, func(name string) lua.LGFunction {
		if !strings.HasPrefix(name, "ui.") {
			return luaapi.Noop
		}
		return func(l *lua.LState) int {
			l.RaiseError("neoharness.%s runs in a TUI; make the action with where = \"tui\"", name)
			return 0
		}
	}, nil)
}

// luaAction is neoharness.action{ name, title, args, where, run }.
func (e *Engine) luaAction(l *lua.LState) int {
	t := l.CheckTable(1)
	a := luaAction{Action: model.Action{Name: lua.LVAsString(t.RawGetString("name")),
		Title: lua.LVAsString(t.RawGetString("title")), Where: lua.LVAsString(t.RawGetString("where"))}}
	// "hub" is the server's old name, and its name on the wire.
	if a.Where == "" || a.Where == "server" {
		a.Where = "hub"
	}
	switch {
	case a.Name == "":
		l.ArgError(1, "an action needs a name")
	case a.Where != "hub" && a.Where != "tui":
		l.ArgError(1, fmt.Sprintf("where is \"server\" or \"tui\", not %q", a.Where))
	case strings.HasPrefix(a.Name, "ui.") || e.builtins[a.Name].Name != "":
		l.ArgError(1, fmt.Sprintf("%s is a built-in action", a.Name))
	}
	if args, ok := t.RawGetString("args").(*lua.LTable); ok {
		a.Args = map[string]string{}
		args.ForEach(func(k, v lua.LValue) { a.Args[k.String()] = v.String() })
	}
	fn, ok := t.RawGetString("run").(*lua.LFunction)
	if !ok {
		l.ArgError(1, "an action needs run = function(ctx, args) ... end")
	}
	// A TUI action runs in the TUI; the server only lists it.
	if a.Where == "hub" {
		a.fn = fn
	}
	e.mu.Lock()
	e.actions[a.Name] = a
	e.mu.Unlock()
	return 0
}

// luaCall is neoharness.call(name, args), on the Lua goroutine. It has no
// context: args name the project and session. Another Lua
// action runs at once, inside this call's time limit.
func (e *Engine) luaCall(l *lua.LState) int {
	name := l.CheckString(1)
	args, _ := luaapi.ToGo(l.OptTable(2, l.NewTable())).(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	var c Ctx
	var out any
	var err error
	e.mu.Lock()
	a, made := e.actions[name]
	e.mu.Unlock()
	if made && a.fn != nil {
		if err = model.CheckArgs(name, a.Args, args); err == nil {
			out, err = e.callLua(a.fn, c, args)
		}
	} else {
		out, err = e.Call(c, name, args)
	}
	if err != nil {
		l.RaiseError("%s: %v", name, err)
	}
	l.Push(luaapi.ViaJSON(l, out))
	return 1
}
