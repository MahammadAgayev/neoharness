package plugins

import (
	"context"
	"fmt"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// A waiting call parks its Go stack (which may contain Lua's pcall).
// The engine runs other jobs until it hands Lua back to that stack.
type waitingCall struct {
	engine *Engine
	thread *lua.LState
	call   pluginCall
	ready  chan struct{}
	paused chan struct{}
	cancel context.CancelFunc
}

func (w *waitingCall) acquire() {
	e := w.engine
	e.resume <- w
	<-w.ready
	w.start()
}

func (w *waitingCall) start() {
	e := w.engine
	ctx, cancel := context.WithTimeout(w.parent(), e.limit)
	w.cancel = cancel
	w.thread.SetContext(ctx)
	w.thread.G.CurrentThread = w.thread
	e.waiting, e.active = w, w.call
	if w.call.ui != nil {
		w.call.ui.loadOptions(w.thread)
	}
}

func (w *waitingCall) parent() context.Context {
	if w.call.parent != nil {
		return w.call.parent
	}
	return w.engine.ctx
}

func (w *waitingCall) release() {
	e := w.engine
	w.call = e.active
	if w.call.ui != nil {
		w.call.ui.unloadOptions()
	}
	w.cancel()
	w.thread.G.CurrentThread = e.L
	e.waiting, e.active = nil, pluginCall{}
	w.paused <- struct{}{}
}

func (e *Engine) runPlugin(call pluginCall, fn *lua.LFunction, args []lua.LValue, done func(lua.LValue, error)) {
	if e.inFlight >= 1024 {
		done(lua.LNil, fmt.Errorf("plugin %s: too many running handlers", call.name))
		return
	}
	thread, _ := e.L.NewThread()
	w := &waitingCall{engine: e, thread: thread, call: call, ready: make(chan struct{}), paused: make(chan struct{})}
	e.inFlight++
	go func() {
		w.start()
		defer w.release()
		if call.Session != "" && len(e.widgets) > 0 {
			defer e.redraw(sessionKey{call.Project, call.Session}, nil)
		}
		defer func() { e.inFlight-- }()
		err := thread.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, args...)
		if call.ui != nil {
			call.ui.captureOptions()
		}
		if err != nil {
			message, _, _ := strings.Cut(err.Error(), "\n")
			if thread.Context().Err() == context.DeadlineExceeded {
				message = fmt.Sprintf("stopped after %s", e.limit)
			}
			source := "init.lua"
			if call.name != "" {
				source = "plugin " + call.name
			}
			done(lua.LNil, fmt.Errorf("%s: %s", source, message))
			return
		}
		done(thread.Get(-1), nil)
	}()
	<-w.paused
}
