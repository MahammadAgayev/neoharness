package script

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

// compatLua keeps two old names. system is exec in a timer: it stops after
// an hour and keeps 1 MB of output, as exec does.
const compatLua = `
local nh = neoharness
function nh.defer(ms, fn) nh.after(ms / 1000, fn) end
function nh.system(argv, fn)
	assert(type(argv) == "table" and #argv > 0, "system needs a command: { \"say\", \"done\" }")
	local words = {}
	for i, arg in ipairs(argv) do words[i] = tostring(arg) end
	nh.after(0, function()
		local r, err = nh.exec(words, { timeout = 3600 })
		r = r or { code = -1, stdout = "", stderr = err }
		if fn then fn(r) elseif r.code ~= 0 then error("system " .. argv[1] .. ": exit " .. r.code) end
	end)
end`

// api makes the neoharness table init.lua sees in the server. The binds,
// colors and options it sets go to a TUI as data (UI); a bind to a function
// runs here when the TUI calls it.
func (e *Engine) api() {
	run := e.rec.Funcs()
	run["hl"] = e.liveHighlight(run["hl"])
	run["action"], run["call"], run["invoke"], run["notify"] = e.luaAction, e.luaCall, e.luaInvoke, e.luaPlainNotify
	run["log"] = func(l *lua.LState) int {
		text := l.CheckString(1)
		level := slog.LevelInfo
		if l.GetTop() > 1 {
			name := text
			text = l.CheckString(2)
			if err := level.UnmarshalText([]byte(name)); err != nil {
				e.log.Info(text, "plugin", e.pluginName(), "lua_level", name)
				return 0
			}
		}
		e.log.Log(context.Background(), level, text, "plugin", e.pluginName())
		return 0
	}
	run["use"], run["plugins.clear"] = e.plugins.use, e.plugins.clear
	run["ui.widget"] = e.luaWidget
	run["ui.open"] = e.luaOpen
	run["ui.pick"], run["ui.input"], run["ui.select"] = e.luaAskPerson(false), e.luaAskPerson(true), e.luaSelect
	run["ui.notify"], run["cmd"] = e.luaNotify, e.luaCmd
	run["exec"] = e.luaExec
	for _, name := range []string{"session.list", "session.view", "session.events", "session.open", "session.send", "session.stop", "session.resolve", "session.reopen"} {
		run[name] = func(l *lua.LState) int { return e.luaBuiltin(l, name, 1) }
	}
	run["on"] = e.luaOn
	run["turn.context"] = e.luaTurnContext
	run["state.get"], run["state.set"] = e.luaStateGet, e.luaStateSet
	run["after"], run["every"] = e.luaTimer(false), e.luaTimer(true)
	run["session.ask"] = e.luaAsk
	run["prompt"] = e.luaPrompt
	run["tool"] = e.luaTool
	run["journal"] = e.luaJournal
	e.rec.Attach(luaapi.Table(e.L, run, func(string) lua.LGFunction { return luaapi.Noop }, e.rec.Set))
	if err := e.L.DoString(compatLua); err != nil {
		panic(err)
	}
}

// luaAction is neoharness.action{ name, title, args, where, run }.
func (e *Engine) luaAction(l *lua.LState) int {
	t := l.CheckTable(1)
	a := luaAction{Action: protocol.Action{Name: lua.LVAsString(t.RawGetString("name")),
		Title: lua.LVAsString(t.RawGetString("title")), Where: lua.LVAsString(t.RawGetString("where")), Lua: true}, plugin: e.pluginName()}
	a.Plugin = a.plugin
	if a.plugin != "" {
		if a.Where != "" {
			l.RaiseError("plugins run in the server; leave out where")
		}
		if command := optionString(t, "command"); validCommand(command) {
			e.ui.Commands[command] = a.Name
		}
	}
	// Older init.lua files can still use "tui" for actions that now run here.
	if a.Where == "" || a.Where == "tui" {
		a.Where = "server"
	}
	switch {
	case a.Name == "":
		l.ArgError(1, "an action needs a name")
	case a.Where != "server":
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
	a.fn = fn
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
	e.mu.Lock()
	_, made := e.actions[name]
	e.mu.Unlock()
	if _, builtin := e.builtins[name]; made && !builtin {
		return e.luaInvoke(l)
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
	if err := actionargs.Check(name, b.Args, args); err != nil {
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
		if err = actionargs.Check(name, a.Args, args); err == nil {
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
