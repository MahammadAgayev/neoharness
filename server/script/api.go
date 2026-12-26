package script

import (
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

// api makes the neoharness table init.lua sees in the server. The TUI's maps,
// colors and options do nothing here; the TUI runs the same file for them.
func (e *Engine) api() {
	L := e.L
	nh := L.NewTable()
	noop := L.NewFunction(func(*lua.LState) int { return 0 })
	for _, k := range []string{"setup", "bind", "unbind", "hl", "cmd"} {
		L.SetField(nh, k, noop)
	}
	keymap := L.NewTable()
	L.SetField(keymap, "set", noop)
	L.SetField(keymap, "del", noop)
	L.SetField(nh, "keymap", keymap)
	L.SetField(nh, "o", L.NewTable())
	ui := L.NewTable()
	inTUI := L.NewFunction(func(l *lua.LState) int {
		l.RaiseError("neoharness.ui runs in a TUI; make the action with where = \"tui\"")
		return 0
	})
	for _, k := range []string{"select", "input", "notify"} {
		L.SetField(ui, k, inTUI)
	}
	L.SetField(nh, "ui", ui)

	L.SetField(nh, "action", L.NewFunction(e.luaAction))
	L.SetField(nh, "call", L.NewFunction(e.luaCall))
	L.SetField(nh, "notify", L.NewFunction(func(l *lua.LState) int {
		e.log("init.lua: %s", l.CheckString(1))
		return 0
	}))
	e.helpers(nh)

	L.SetGlobal("neoharness", nh)
	L.PreloadModule("neoharness", func(l *lua.LState) int { l.Push(nh); return 1 })
	for _, name := range []string{"neoharness.agents", "neoharness.claude"} {
		L.PreloadModule(name, func(l *lua.LState) int {
			mod := l.NewTable()
			l.SetField(mod, "setup", noop)
			l.Push(mod)
			return 1
		})
	}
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
	args, _ := toGo(l.OptTable(2, l.NewTable())).(map[string]any)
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
	l.Push(toLua(l, out))
	return 1
}
