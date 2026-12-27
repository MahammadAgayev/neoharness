package script

import (
	"errors"
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

// compatLua keeps two old names. system is exec in a timer: it stops after
// an hour and keeps 1 MB of output, as exec does.
const compatLua = `
local nh = neoharness
function nh.defer(ms, fn) nh.after(ms / 1000, fn) end
function nh.system(argv, fn)
	assert(type(argv) == "table" and #argv > 0, "system needs a command: { \"say\", \"done\" }")
	nh.after(0, function()
		local r, err = nh.exec(argv, { timeout = 3600 })
		r = r or { code = -1, stdout = "", stderr = err }
		if fn then fn(r) elseif r.code ~= 0 then error("system " .. argv[1] .. ": exit " .. r.code) end
	end)
end`

// api makes the neoharness table init.lua sees in the server. The TUI's maps,
// colors and options do nothing here; the TUI runs the same file for them.
func (e *Engine) api() {
	run := map[string]lua.LGFunction{
		"action": e.luaAction,
		"call":   e.luaCall,
		"invoke": e.luaInvoke,
		"notify": func(l *lua.LState) int {
			e.log("init.lua: %s", l.CheckString(1))
			return 0
		},
	}
	run["log"] = func(l *lua.LState) int {
		level, text := "info", l.CheckString(1)
		if l.GetTop() > 1 {
			level, text = text, l.CheckString(2)
		}
		e.log("lua %s %s: %s", level, e.pluginName(), text)
		return 0
	}
	run["use"], run["plugins.clear"] = e.plugins.use, e.plugins.clear
	run["ui.widget"], run["hl"] = e.luaWidget, e.luaHighlight
	run["bind"], run["unbind"] = e.luaBind(false), e.luaBind(true)
	run["ui.pick"], run["ui.input"] = e.luaAskPerson(false), e.luaAskPerson(true)
	run["ui.notify"], run["cmd"] = e.luaNotify, e.luaCmd
	run["exec"] = e.luaExec
	for _, name := range []string{"session.list", "session.view", "session.events", "session.open", "session.send", "session.stop", "session.resolve", "session.reopen"} {
		run[name] = func(l *lua.LState) int { return e.luaBuiltin(l, name, 1) }
	}
	run["on"] = e.luaOn
	run["state.get"], run["state.set"] = e.luaStateGet, e.luaStateSet
	run["after"], run["every"] = e.luaTimer(false), e.luaTimer(true)
	run["session.ask"] = e.luaAsk
	run["prompt"] = e.luaPrompt
	run["tool"] = e.luaTool
	run["journal"] = e.luaJournal
	luaapi.Table(e.L, run, func(name string) lua.LGFunction {
		if !strings.HasPrefix(name, "ui.") {
			return luaapi.Noop
		}
		return func(l *lua.LState) int {
			l.RaiseError("neoharness.%s runs in a TUI; make the action in init.lua with where = \"tui\"", name)
			return 0
		}
	}, nil)
	if err := e.L.DoString(compatLua); err != nil {
		panic(err)
	}
}

// luaAction is neoharness.action{ name, title, args, where, run }.
func (e *Engine) luaAction(l *lua.LState) int {
	t := l.CheckTable(1)
	a := luaAction{Action: model.Action{Name: lua.LVAsString(t.RawGetString("name")),
		Title: lua.LVAsString(t.RawGetString("title")), Where: lua.LVAsString(t.RawGetString("where"))}, plugin: e.pluginName()}
	a.Plugin = a.plugin
	if a.plugin != "" {
		if a.Where != "" {
			l.RaiseError("plugins run in the server; leave out where")
		}
		if command := optionString(t, "command"); validCommand(command) {
			e.ui.Commands[command] = a.Name
		}
	}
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

// luaCall runs a built-in action in the active callback's context.
func (e *Engine) luaCall(l *lua.LState) int {
	name := l.CheckString(1)
	if strings.HasPrefix(name, "ui.") {
		return e.luaUIAction(l, name)
	}
	return e.luaBuiltin(l, name, 2)
}

func (e *Engine) luaBuiltin(l *lua.LState, name string, at int) int {
	if e.reading {
		return luaFailure(l, errReading)
	}
	b, ok := e.builtins[name]
	if !ok {
		return luaFailure(l, fmt.Errorf("no built-in action %q", name))
	}
	args, err := luaapi.Args(l.Get(at))
	if err != nil {
		return luaFailure(l, err)
	}
	if err := model.CheckArgs(name, b.Args, args); err != nil {
		return luaFailure(l, err)
	}
	out, err := b.fn(Ctx{Project: e.active.Project, Session: e.active.Session}, args)
	if err != nil {
		return luaFailure(l, err)
	}
	if out == nil {
		out = true
	}
	l.Push(luaapi.ActionResult(name, luaapi.ViaJSON(l, out)))
	return 1
}

func (e *Engine) luaInvoke(l *lua.LState) int {
	if e.waiting == nil || e.waiting.thread != l || e.reading {
		return luaFailure(l, errors.New("invoke needs a server callback"))
	}
	name := l.CheckString(1)
	args, err := luaapi.Args(l.Get(2))
	if err != nil {
		return luaFailure(l, err)
	}
	var out any
	e.mu.Lock()
	a, made := e.actions[name]
	e.mu.Unlock()
	if made && a.fn != nil {
		if err = model.CheckArgs(name, a.Args, args); err == nil {
			active := e.active
			active.name = a.plugin
			err = e.withPlugin(active, func() error {
				out, err = callLua(l, a.fn, active, args)
				return err
			})
		}
	} else {
		err = fmt.Errorf("no server Lua action %q", name)
	}
	if err != nil {
		return luaFailure(l, err)
	}
	l.Push(luaapi.ViaJSON(l, out))
	return 1
}
