package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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

// uiAction is a built-in action that runs in this TUI.
func (a *App) uiAction(name string, args map[string]any) (func(), bool) {
	need := func(fn func()) func() {
		return func() {
			if a.workspace == "" {
				a.notify(noProject, a.th.Fg3)
				return
			}
			fn()
		}
	}
	switch name {
	case "ui.sessions":
		return need(a.showList), true
	case "ui.sessions_all":
		return a.showAllSessions, true
	case "ui.pick_session":
		return need(a.pickSessions), true
	case "ui.waits":
		return a.openWaits, true
	case "ui.grep":
		return need(a.pickGrep), true
	case "ui.coordinator":
		return need(a.goCoordinator), true
	case "ui.todo":
		return need(a.toggleTodo), true
	case "ui.yank":
		return a.yank, true
	case "ui.diff":
		return need(func() { a.openGitDiff("") }), true
	case "ui.stack":
		return need(a.pickStack), true
	case "ui.stack_next":
		return func() { a.stackMove(1) }, true
	case "ui.stack_prev":
		return func() { a.stackMove(-1) }, true
	case "ui.stage":
		return func() { a.gitStage(opStage) }, true
	case "ui.unstage":
		return func() { a.gitStage(opUnstage) }, true
	case "ui.toggle_stage":
		return a.gitToggle, true
	case "ui.discard":
		return func() { a.gitStage(opDiscard) }, true
	case "ui.toggle_diff":
		return func() { a.gitFold(foldToggle) }, true
	case "ui.open_diff":
		return func() { a.gitFold(foldOpen) }, true
	case "ui.close_diff":
		return func() { a.gitFold(foldClose) }, true
	case "ui.note":
		return a.gitNote, true
	case "ui.commit":
		amend, _ := args["amend"].(bool)
		return func() { a.gitCommit(amend) }, true
	case "ui.notify":
		text, _ := args["text"].(string)
		return func() { a.notify(text, a.th.Fg) }, true
	}
	return nil, false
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
	if t, ok := a.tuiActions[name]; ok && t.fn != nil {
		if err := model.CheckArgs(name, t.Args, args); err != nil {
			return nil, err
		}
		L := a.lua
		if err := L.CallByParam(lua.P{Fn: t.fn, NRet: 1, Protect: true}, luaValue(L, a.here()), luaValue(L, args)); err != nil {
			first, _, _ := strings.Cut(err.Error(), "\n")
			return nil, errors.New(first)
		}
		ret := L.Get(-1)
		L.Pop(1)
		return goValue(ret), nil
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
	in, err := model.ParseArgs(args[1:], a.actionArgs(args[0]))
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
	if t, ok := a.tuiActions[name]; ok {
		return t.Args
	}
	if d, ok := a.c.(doer); ok {
		acts, _ := d.Actions()
		if i := slices.IndexFunc(acts, func(x model.Action) bool { return x.Name == name }); i >= 0 {
			return acts[i].Args
		}
	}
	return nil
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

func goValue(v lua.LValue) any {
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
				list = append(list, goValue(v.RawGetInt(i)))
			}
			return list
		}
		m := map[string]any{}
		v.ForEach(func(k, x lua.LValue) { m[k.String()] = goValue(x) })
		return m
	}
	return nil
}

func luaValue(L *lua.LState, x any) lua.LValue {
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
			t.Append(luaValue(L, e))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			t.RawSetString(k, luaValue(L, e))
		}
		return t
	}
	return lua.LNil
}
