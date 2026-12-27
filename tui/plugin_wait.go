package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
	lua "github.com/yuin/gopher-lua"
)

var errUICallback = errors.New("this call needs a UI callback")

// When a callback waits for the user or server, hand Lua back to the worker.
// Its Go stack stays intact, including any pcall frames.
type uiWait struct {
	ui     *pluginUI
	root   *lua.LState
	thread *lua.LState
	job    pluginJob
	plugin string
	ready  chan struct{}
	paused chan struct{}
	cancel context.CancelFunc
}

func (w *uiWait) start() {
	ctx, cancel := context.WithTimeout(w.context(), time.Second)
	w.cancel = cancel
	w.thread.SetContext(ctx)
	w.thread.G.CurrentThread = w.thread
	w.ui.waiting, w.ui.active, w.ui.job = w, w.plugin, w.job
}

func (w *uiWait) context() context.Context {
	if w.job.timer != nil {
		return w.job.timer.ctx
	}
	return w.ui.ctx
}

func (w *uiWait) release() {
	w.plugin = w.ui.active
	w.cancel()
	w.thread.G.CurrentThread = w.root
	w.ui.waiting, w.ui.active = nil, ""
	w.paused <- struct{}{}
}

func (w *uiWait) wait(run func()) {
	w.release()
	run()
	w.ui.resume <- w
	<-w.ready
	w.start()
}

func (w *uiWait) resume() {
	w.ready <- struct{}{}
	<-w.paused
}

func (ui *pluginUI) runCallback(root *lua.LState, job pluginJob, cb pluginCallback) {
	if ui.running >= 128 {
		if job.timer != nil {
			ui.stopTimer(job.timer)
		}
		ui.post(evPluginFrame{err: errors.New("too many waiting UI callbacks")})
		return
	}
	req := pluginFrameRequest{key: pluginFrameKey{project: job.view.Workspace, session: job.view.Name}, view: job.view}
	thread, _ := root.NewThread()
	w := &uiWait{ui: ui, root: root, thread: thread, job: job, plugin: cb.plugin,
		ready: make(chan struct{}), paused: make(chan struct{})}
	ui.running++
	go func() {
		w.start()
		defer w.release()
		defer func() { ui.running-- }()
		if job.timer != nil {
			defer ui.timerDone(job.timer)
		}
		ctx := pluginContext(thread, cb.plugin, req)
		origin := job.kind
		if job.kind == "widget" {
			origin = "key"
		}
		thread.SetField(ctx, "origin", lua.LString(origin))
		thread.SetField(ctx, "expanded", lua.LBool(job.expanded))
		if err := thread.CallByParam(lua.P{Fn: cb.fn, NRet: 1, Protect: true}, ctx, luaapi.ViaJSON(thread, job.args)); err != nil {
			ui.post(evPluginFrame{err: fmt.Errorf("plugin %s: %w", cb.plugin, err)})
		} else if out := lua.LVAsString(thread.Get(-1)); out != "" && job.kind != "event" {
			ui.post(evPluginFrame{notice: out})
		}
		ui.post(evPluginFrame{redraw: true})
	}()
	<-w.paused
}

type pluginUICall struct {
	name string
	args map[string]any
	done chan bool
}

func (ui *pluginUI) call(l *lua.LState, name string, at int) int {
	w := ui.waiting
	if w == nil || w.thread != l {
		return luaapi.Failure(l, errUICallback)
	}
	args, err := luaapi.Args(l.Get(at))
	if err != nil {
		return luaapi.Failure(l, err)
	}
	if strings.HasPrefix(name, "ui.") {
		req := &pluginUICall{name: name, args: args, done: make(chan bool, 1)}
		var ok bool
		w.wait(func() {
			ui.post(evPluginFrame{requestUI: req})
			select {
			case ok = <-req.done:
			case <-w.context().Done():
			}
		})
		if !ok {
			return luaapi.Failure(l, fmt.Errorf("no UI action %q", name))
		}
		l.Push(lua.LTrue)
		return 1
	}
	return ui.remote(l, name, "builtin", args)
}

func (ui *pluginUI) remote(l *lua.LState, name, kind string, args map[string]any) int {
	if ui.client == nil {
		return luaapi.Failure(l, errors.New("this server does not run actions"))
	}
	var out any
	var err error
	w := ui.waiting
	call := serverapi.Call{Name: name, Kind: kind, Args: args, Project: ui.job.view.Workspace, Session: ui.job.view.Name}
	w.wait(func() {
		var raw json.RawMessage
		if client, ok := ui.client.(interface {
			DoContext(context.Context, serverapi.Call) (json.RawMessage, error)
		}); ok {
			raw, err = client.DoContext(w.context(), call)
		} else {
			raw, err = ui.client.Do(call)
		}
		if err == nil && len(raw) > 0 {
			err = json.Unmarshal(raw, &out)
		}
	})
	if err != nil {
		return luaapi.Failure(l, err)
	}
	value := luaapi.ToLua(l, out)
	if kind == "builtin" {
		value = luaapi.ActionResult(name, value)
	}
	l.Push(value)
	return 1
}

func (ui *pluginUI) invoke(l *lua.LState) int {
	if ui.waiting == nil || ui.waiting.thread != l {
		return luaapi.Failure(l, errUICallback)
	}
	name := l.CheckString(1)
	args, err := luaapi.Args(l.Get(2))
	if err != nil {
		return luaapi.Failure(l, err)
	}
	cb, ok := ui.actions[localAction+name]
	if !ok {
		return ui.remote(l, name, "lua", args)
	}
	if err := model.CheckArgs(name, ui.actionSpecs[name].Args, args); err != nil {
		return luaapi.Failure(l, err)
	}
	previous := ui.active
	ui.active = cb.plugin
	defer func() { ui.active = previous }()
	view := ui.job.view
	req := pluginFrameRequest{key: pluginFrameKey{project: view.Workspace, session: view.Name}, view: view}
	ctx := pluginContext(l, cb.plugin, req)
	l.SetField(ctx, "origin", lua.LString(ui.job.kind))
	if err := l.CallByParam(lua.P{Fn: cb.fn, NRet: 1, Protect: true}, ctx, luaapi.ViaJSON(l, args)); err != nil {
		return luaapi.Failure(l, err)
	}
	return 1
}

func (ui *pluginUI) state(l *lua.LState) int {
	if ui.waiting == nil || ui.waiting.thread != l {
		return luaapi.Failure(l, errUICallback)
	}
	spec := l.CheckTable(1)
	plugin := lua.LVAsString(spec.RawGetString("plugin"))
	if plugin == "" {
		plugin = ui.active
	}
	key := lua.LVAsString(spec.RawGetString("key"))
	session, project := lua.LVAsString(spec.RawGetString("session")), lua.LVAsString(spec.RawGetString("project"))
	view := ui.job.view
	if session != "" && session != view.Name || project != "" && project != view.Workspace {
		if n := ui.remote(l, "session.view", "builtin", map[string]any{"project": project, "session": session}); n != 1 {
			return n
		}
		remote := l.Get(-1)
		plugins, _ := l.GetField(remote, "plugins").(*lua.LTable)
		if plugins == nil {
			l.Push(lua.LNil)
			return 1
		}
		state := plugins.RawGetString(plugin)
		if state == lua.LNil {
			l.Push(lua.LNil)
		} else {
			l.Push(l.GetField(state, key))
		}
		return 1
	}
	l.Push(luaapi.ViaJSON(l, view.Plugins[plugin][key]))
	return 1
}
