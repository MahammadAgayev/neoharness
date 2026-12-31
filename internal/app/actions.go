package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// doer is a client that runs the server's actions; the server's client does.
type doer interface {
	Actions() ([]protocol.Action, error)
	Do(call serverapi.Call) (json.RawMessage, error)
}

// uiActions are the built-in actions that run in this TUI, by name. They are
// exactly protocol.UIActions, which the server lists; a test holds them to it.
// A function, not a var: the actions reach back into the key loop.
func uiActions() map[string]func(a *App, args map[string]any) {
	return map[string]func(a *App, args map[string]any){
		"ui.sessions":     inProject((*App).showList),
		"ui.pick_session": inProject((*App).pickSessions),
		"ui.waits":        func(a *App, _ map[string]any) { a.openWaits() },
		"ui.grep":         inProject((*App).pickGrep),
		"ui.yank":         func(a *App, _ map[string]any) { a.ed.Yank() },
		"ui.diff":         inProject(func(a *App) { a.openReview("") }),
		"ui.stage_list":   inProject((*App).openStage),
		"ui.toggle_widget": func(a *App, args map[string]any) {
			plugin, _ := args["plugin"].(string)
			a.toggleWidgets(plugin)
		},
		"ui.stage":        func(a *App, _ map[string]any) { a.gitStage(opStage) },
		"ui.unstage":      func(a *App, _ map[string]any) { a.gitStage(opUnstage) },
		"ui.toggle_stage": func(a *App, _ map[string]any) { a.gitToggle() },
		"ui.discard":      func(a *App, _ map[string]any) { a.gitStage(opDiscard) },
		"ui.toggle_diff":  func(a *App, _ map[string]any) { a.gitFold(foldToggle) },
		"ui.open_diff":    func(a *App, _ map[string]any) { a.gitFold(foldOpen) },
		"ui.close_diff":   func(a *App, _ map[string]any) { a.gitFold(foldClose) },
		"ui.ask":          func(a *App, _ map[string]any) { a.askAboutChunk() },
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
		if a.srv.workspace == "" {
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
	c := map[string]any{"project": a.srv.workspace}
	if a.ed.Cur != nil && a.ed.Cur.Buf.Kind == buffers.KindChat {
		c["session"] = a.ed.Cur.Buf.Session
	}
	return c
}

// runAction runs an action: a ui one here, any other in the server.
func (a *App) runAction(name string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if fn, ok := a.uiAction(name, args); ok {
		fn()
		return nil, nil
	}
	if strings.HasPrefix(name, "ui.") {
		return nil, fmt.Errorf("no action %q", name)
	}
	d, ok := a.srv.Client.(doer)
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
	in, err := actionargs.Parse(args[1:], info.Args)
	if err == nil && (info.Lua || info.Plugin != "") {
		session, _ := a.here()["session"].(string)
		a.runPluginAction(args[0], session, in, true, 0)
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

func (a *App) actionInfo(name string) protocol.Action {
	if d, ok := a.srv.Client.(doer); ok {
		acts, _ := d.Actions()
		if i := slices.IndexFunc(acts, func(x protocol.Action) bool { return x.Name == name }); i >= 0 {
			return acts[i]
		}
	}
	return protocol.Action{}
}
