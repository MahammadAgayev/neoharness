package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
	lua "github.com/yuin/gopher-lua"
)

// doer is a client that runs the server's actions; the server's client does.
type doer interface {
	Actions() ([]model.Action, error)
	Do(call serverapi.Call) (json.RawMessage, error)
}

// tuiAction is an action init.lua made with where = "tui".
type tuiAction struct {
	model.Action
	fn *lua.LFunction
}

// uiActions are the built-in actions that run in this TUI, by name. They are
// exactly model.UIActions, which the server lists; a test holds them to it.
// A function, not a var: the actions reach back into the key loop.
func uiActions() map[string]func(a *App, args map[string]any) {
	return map[string]func(a *App, args map[string]any){
		"ui.sessions":     inProject((*App).showList),
		"ui.sessions_all": func(a *App, _ map[string]any) { a.showAllSessions() },
		"ui.pick_session": inProject((*App).pickSessions),
		"ui.waits":        func(a *App, _ map[string]any) { a.openWaits() },
		"ui.grep":         inProject((*App).pickGrep),
		"ui.coordinator":  inProject((*App).goCoordinator),
		"ui.yank":         func(a *App, _ map[string]any) { a.yank() },
		"ui.diff":         inProject(func(a *App) { a.openGitDiff("") }),
		"ui.stack":        inProject((*App).pickStack),
		"ui.stack_next":   func(a *App, _ map[string]any) { a.stackMove(1) },
		"ui.stack_prev":   func(a *App, _ map[string]any) { a.stackMove(-1) },
		"ui.stage":        func(a *App, _ map[string]any) { a.gitStage(opStage) },
		"ui.unstage":      func(a *App, _ map[string]any) { a.gitStage(opUnstage) },
		"ui.toggle_stage": func(a *App, _ map[string]any) { a.gitToggle() },
		"ui.discard":      func(a *App, _ map[string]any) { a.gitStage(opDiscard) },
		"ui.toggle_diff":  func(a *App, _ map[string]any) { a.gitFold(foldToggle) },
		"ui.open_diff":    func(a *App, _ map[string]any) { a.gitFold(foldOpen) },
		"ui.close_diff":   func(a *App, _ map[string]any) { a.gitFold(foldClose) },
		"ui.note":         func(a *App, _ map[string]any) { a.gitNote() },
		"ui.commit": func(a *App, args map[string]any) {
			amend, _ := args["amend"].(bool)
			a.gitCommit(amend)
		},
		"ui.notify": func(a *App, args map[string]any) {
			text, _ := args["text"].(string)
			a.notify(text, a.th.Fg)
		},
	}
}

// inProject runs fn only when a project is open.
func inProject(fn func(*App)) func(*App, map[string]any) {
	return func(a *App, _ map[string]any) {
		if a.workspace == "" {
			a.notify(noProject, a.th.Fg3)
			return
		}
		fn(a)
	}
}

// uiAction is a built-in action that runs in this TUI.
func (a *App) uiAction(name string, args map[string]any) (func(), bool) {
	fn, ok := uiActions()[name]
	if !ok {
		return nil, false
	}
	return func() { fn(a, args) }, true
}

// here is where an action runs from: this project, and the session in the
// window.
func (a *App) here() map[string]any {
	c := map[string]any{"project": a.workspace}
	if a.cur != nil && a.cur.Buf.Kind == KindChat {
		c["session"] = a.cur.Buf.Session
	}
	return c
}

// runAction runs an action: a ui one or one of init.lua's here, any other
// in the server.
func (a *App) runAction(name string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if fn, ok := a.uiAction(name, args); ok {
		fn()
		return nil, nil
	}
	if a.plugins != nil {
		if spec, ok := a.plugins.actions[name]; ok {
			if err := model.CheckArgs(name, spec.Args, args); err != nil {
				return nil, err
			}
			a.pluginJob(pluginJob{kind: "command", name: localAction + name, view: a.sessions[a.cur.Buf.Session], args: args})
			return nil, nil
		}
	}
	if t, ok := a.tuiActions[name]; ok && t.fn != nil {
		if err := model.CheckArgs(name, t.Args, args); err != nil {
			return nil, err
		}
		L := a.lua
		if err := L.CallByParam(lua.P{Fn: t.fn, NRet: 1, Protect: true}, luaapi.ToLua(L, a.here()), luaapi.ToLua(L, args)); err != nil {
			first, _, _ := strings.Cut(err.Error(), "\n")
			return nil, errors.New(first)
		}
		ret := L.Get(-1)
		L.Pop(1)
		return luaapi.Result(ret)
	}
	if strings.HasPrefix(name, "ui.") {
		return nil, fmt.Errorf("no action %q", name)
	}
	d, ok := a.c.(doer)
	if !ok {
		return nil, errors.New("this server runs no actions")
	}
	h := a.here()
	call := serverapi.Call{Name: name, Args: args}
	call.Project, _ = h["project"].(string)
	call.Session, _ = h["session"].(string)
	raw, err := d.Do(call)
	if err != nil {
		return nil, err
	}
	var out any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if m, ok := out.(map[string]any); ok && len(m) == 0 {
		out = nil
	}
	return out, nil
}

// doCmd is :do <action> [KEY=VALUE...]. A result shows on the command line.
func (a *App) doCmd(args []string) {
	if len(args) == 0 {
		a.notify("usage: :do <action> [KEY=VALUE...]", a.th.Fg3)
		return
	}
	info := a.actionInfo(args[0])
	in, err := model.ParseArgs(args[1:], info.Args)
	if err == nil && info.Plugin != "" && info.Where != "tui" {
		session, _ := a.here()["session"].(string)
		a.doPluginAction(args[0], session, in)
		return
	}
	if err == nil {
		var out any
		if out, err = a.runAction(args[0], in); err == nil && out != nil {
			b, _ := json.Marshal(out)
			a.notify(string(b), a.th.Fg)
		}
	}
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
}

// actionArgs is an action's argument types, so KEY=VALUE reads as them.
func (a *App) actionArgs(name string) map[string]string {
	return a.actionInfo(name).Args
}

func (a *App) actionInfo(name string) model.Action {
	if a.plugins != nil {
		if spec, ok := a.plugins.actions[name]; ok {
			return spec
		}
	}
	if t, ok := a.tuiActions[name]; ok {
		return t.Action
	}
	if d, ok := a.c.(doer); ok {
		acts, _ := d.Actions()
		if i := slices.IndexFunc(acts, func(x model.Action) bool { return x.Name == name }); i >= 0 {
			return acts[i]
		}
	}
	return model.Action{}
}

func (a *App) doPluginAction(name, session string, args map[string]any) {
	d, ok := a.c.(doer)
	if !ok {
		a.notify("this server runs no actions", a.th.Alert)
		return
	}
	call := serverapi.Call{Name: name, Args: args, Project: a.workspace, Session: session}
	a.notify("running "+name+"…", a.th.Fg3)
	go func() {
		raw, err := d.Do(call)
		var text string
		switch {
		case err != nil:
			text = err.Error()
		case json.Unmarshal(raw, &text) != nil:
			text = string(raw)
		}
		if text == "" {
			text = name + " done"
		}
		a.s.PostEventWait(evNotice{workspace: call.Project, text: text})
	}()
}

// luaSelect is neoharness.ui.select(items, opts, fn): the picker over items,
// strings or { label, detail } tables; fn gets the chosen one and its index.
func (a *App) luaSelect(l *lua.LState) int {
	items, opts, fn := l.CheckTable(1), l.OptTable(2, l.NewTable()), l.CheckFunction(3)
	title := lua.LVAsString(opts.RawGetString("prompt"))
	if title == "" {
		title = "select"
	}
	var rows []pickItem
	for i := 1; i <= items.Len(); i++ {
		v := items.RawGetInt(i)
		it := pickItem{label: v.String()}
		if t, ok := v.(*lua.LTable); ok {
			it.label, it.detail = lua.LVAsString(t.RawGetString("label")), lua.LVAsString(t.RawGetString("detail"))
		}
		it.run = func() {
			if err := l.CallByParam(lua.P{Fn: fn, Protect: true}, v, lua.LNumber(i)); err != nil {
				a.notify(err.Error(), a.th.Alert)
			}
		}
		rows = append(rows, it)
	}
	a.openPicker(title, func(q string) []pickItem { return fuzzy(rows, q) })
	return 0
}
