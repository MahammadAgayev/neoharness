// Package lua is the Lua engine of the server. It runs init.lua and the
// plugins: the actions they make and the signals they hook, so they work with
// no TUI open and from the shell. A plugin calls the functions of package api
// through the neoharness table, and values cross between Lua and Go here.
//
// One goroutine owns the Lua state; gopher-lua is not safe to share. What a
// config adds to a TUI is recorded as data (Recorder), for the TUI.
package lua

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

// Limit is how long one Lua call may run. A slow action must not hold up
// the others, so a script waits with neoharness.exec and neoharness.after.
const Limit = 5 * time.Second

// Source is a Lua file to run: defaults.lua, then init.lua. A source named
// DefaultsName is defaults.lua, whose binds go under the others.
type Source struct{ Name, Text string }

const DefaultsName = "defaults.lua"

type luaAction struct {
	protocol.Action
	fn     *lua.LFunction
	plugin string
	// hidden is a function of a bind or a widget, for the TUI only.
	hidden bool
}

var (
	errStopped = errors.New("the script engine stopped")
	errReading = errors.New("only state.get works while a board line or a widget renders")
)

// Engine runs actions and signal handlers.
type Engine struct {
	h         Server
	log       *slog.Logger
	builtins  map[string]builtin
	jobs      chan func()
	done      chan struct{}
	started   chan struct{}
	stopOnce  sync.Once
	startOnce sync.Once
	// ctx ends with Close, and with it the commands of neoharness.exec.
	ctx    context.Context
	cancel context.CancelFunc
	limit  time.Duration

	mu      sync.Mutex
	actions map[string]luaAction
	// asked are the prompts that wait for the person, by token.
	asked      map[string]askedPrompt
	askedCount int

	drawMu sync.Mutex
	views  map[sessionKey]protocol.SessionView
	stale  map[sessionKey]bool

	// Touched only on the Lua goroutine.
	L              *lua.LState
	plugins        *startup
	ui             protocol.PluginUI
	rec            *Recorder
	binds          int
	widgets        []luaWidget
	reported       map[string]bool
	pluginHandlers map[string][]pluginHandler
	turnContext    []pluginHandler
	active         pluginCall
	waiting        *waitingCall
	resume         chan *waitingCall
	inFlight       int
	timers         map[*pluginTimer]bool
	prompts        []string
	tools          map[string]pluginTool
	// reading is set while Lua renders a widget, which may only read.
	reading bool
}

// New runs the sources and starts the Lua goroutine. A Lua error in a
// source is returned and the engine still runs, with what loaded before it.
func New(h Server, log *slog.Logger, configDir string, srcs ...Source) (*Engine, error) {
	e, err := Prepare(h, log, configDir, srcs...)
	e.Start()
	return e, err
}

// Prepare loads a runtime without subscribing to server events yet.
func Prepare(h Server, log *slog.Logger, configDir string, srcs ...Source) (*Engine, error) {
	e := &Engine{h: h, log: log, limit: Limit, jobs: make(chan func(), 64), done: make(chan struct{}), started: make(chan struct{}),
		actions:        map[string]luaAction{},
		pluginHandlers: map[string][]pluginHandler{}, timers: map[*pluginTimer]bool{}}
	e.tools = make(map[string]pluginTool)
	e.asked = make(map[string]askedPrompt)
	e.views, e.stale = make(map[sessionKey]protocol.SessionView), make(map[sessionKey]bool)
	e.reported = make(map[string]bool)
	e.ui = protocol.PluginUI{Commands: map[string]string{}, Views: map[string]string{}}
	e.ui.Commands["sessions all"] = "sessions.all"
	e.rec = &Recorder{Loading: true}
	e.rec.Func = func(v lua.LValue) string {
		e.binds++
		return e.callback(fmt.Sprintf("%s.bind.%d", cmp.Or(e.plugins.name, "init"), e.binds), v)
	}
	e.plugins = &startup{dir: configDir}
	e.resume = make(chan *waitingCall)
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.builtins = builtins(h)
	e.L = lua.NewState()
	e.api()
	var errs []error
	for _, s := range srcs {
		e.rec.Name, e.rec.From = s.Name, protocol.BindInit
		if s.Name == DefaultsName {
			e.rec.From = protocol.BindDefaults
		}
		if err := e.run(func() error { return e.L.DoString(s.Text) }); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
		}
	}
	e.rec.Name, e.rec.From = "", ""
	errs = append(errs, e.plugins.load(e.L, e.run))
	e.rec.Loading = false
	slices.SortStableFunc(e.widgets, func(a, b luaWidget) int { return a.order - b.order })
	go e.loop()
	return e, errors.Join(errs...)
}

func (e *Engine) Start() {
	e.startOnce.Do(func() {
		ch, stop := e.h.Subscribe()
		close(e.started)
		go e.watch(ch, stop)
	})
}

// Close stops the Lua goroutine; calls after it fail.
func (e *Engine) Close() {
	e.stopOnce.Do(func() { e.cancel(); close(e.done) })
}

func (e *Engine) loop() {
	defer e.L.Close()
	defer func() {
		for t := range e.timers {
			t.cancel()
		}
	}()
	select {
	case <-e.started:
	case <-e.done:
		return
	}
	resume := func(w *waitingCall) {
		w.ready <- struct{}{}
		<-w.paused
	}
	for {
		select {
		case job := <-e.jobs:
			job()
		case w := <-e.resume:
			resume(w)
		case <-e.done:
			for e.inFlight > 0 {
				resume(<-e.resume)
			}
			return
		}
	}
}

// onLua runs fn on the Lua goroutine and waits for it.
func (e *Engine) onLua(fn func() error) error {
	errc := make(chan error, 1)
	select {
	case e.jobs <- func() { errc <- fn() }:
	case <-e.done:
		return errStopped
	}
	select {
	case err := <-errc:
		return err
	case <-e.done:
		return errStopped
	}
}

// later queues fn on the Lua goroutine and does not wait.
func (e *Engine) later(fn func()) {
	go func() {
		select {
		case e.jobs <- fn:
		case <-e.done:
		}
	}()
}

// run runs Lua with the time limit.
func (e *Engine) run(fn func() error) error { return e.runFor(e.limit, fn) }

func (e *Engine) runFor(limit time.Duration, fn func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	e.L.SetContext(ctx)
	defer e.L.RemoveContext()
	err := fn()
	// Lua's traceback names only its own frames; the first line is the error.
	if err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		err = errors.New(first)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("stopped after %s; wait with neoharness.exec or neoharness.after", limit)
	}
	return err
}

// Actions lists every action, built-in and made, by name.
func (e *Engine) Actions() []protocol.Action {
	var out []protocol.Action
	for _, b := range e.builtins {
		out = append(out, b.Action)
	}
	out = append(out, protocol.UIActions...)
	e.mu.Lock()
	for _, a := range e.actions {
		if !a.hidden {
			out = append(out, a.Action)
		}
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b protocol.Action) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Call runs an action and returns its result: a protocol.UIReply for a TUI.
func (e *Engine) Call(c Ctx, name string, args map[string]any) (any, error) {
	switch c.Kind {
	case "event":
		if name != "ui.back" {
			return nil, fmt.Errorf("no event %q from a TUI", name)
		}
		e.back(c.Project, args)
		return nil, nil
	case "answer":
		return e.answer(c, name, args)
	}
	out, err := e.call(c, name, args)
	if _, replied := out.(protocol.UIReply); c.UI && err == nil && !replied {
		out = protocol.UIReply{Result: out}
	}
	return out, err
}

func (e *Engine) call(c Ctx, name string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if b, ok := e.builtins[name]; ok && c.Kind != "lua" {
		if err := actionargs.Check(name, b.Args, args); err != nil {
			return nil, err
		}
		out, err := b.fn(c, args)
		if out == nil && err == nil && c.Kind == "builtin" {
			out = true
		}
		return out, err
	}
	if c.Kind == "builtin" {
		return nil, fmt.Errorf("no built-in action %q", name)
	}
	e.mu.Lock()
	a, ok := e.actions[name]
	e.mu.Unlock()
	switch {
	case !ok && strings.HasPrefix(name, "ui."):
		return nil, fmt.Errorf("%s runs in a TUI", name)
	case !ok:
		return nil, fmt.Errorf("no action %q; neoharness actions lists them", name)
	}
	if err := actionargs.Check(name, a.Args, args); err != nil {
		return nil, err
	}
	var ui *uiCall
	if c.UI {
		ui = &uiCall{prompts: make(chan protocol.UIPrompt), done: make(chan outcome, 1), uiConfig: uiConfig{startOptions: c.UIOptions}}
	}
	return e.runAndWait(c.request(), a.plugin, "command", protocol.PluginTarget{Project: c.Project, Session: c.Session}, a.fn, args, ui)
}

// runAndWait runs fn for a request. With ui it returns at the first prompt
// too, and fn goes on when the person answers.
func (e *Engine) runAndWait(request context.Context, plugin, origin string, target protocol.PluginTarget, fn *lua.LFunction, args map[string]any, ui *uiCall) (any, error) {
	parent, cancel := context.WithCancel(e.ctx)
	done := make(chan outcome, 1)
	if ui != nil {
		ui.cancel, done = cancel, ui.done
	} else {
		defer cancel()
	}
	err := e.onLua(func() error {
		if err := request.Err(); err != nil {
			return err
		}
		call := pluginCall{PluginTarget: e.h.PluginContext(target), name: plugin, origin: origin, parent: parent, ui: ui}
		e.runPlugin(call, fn, []lua.LValue{e.luaContext(e.L, call), ViaJSON(e.L, args)}, func(v lua.LValue, err error) {
			var value any
			if err == nil {
				value, err = Result(v)
			}
			done <- outcome{value, err}
		})
		return nil
	})
	if err != nil {
		cancel()
		return nil, err
	}
	if ui != nil {
		return e.waitUI(request, ui)
	}
	select {
	case r := <-done:
		return r.value, r.err
	case <-request.Done():
		return nil, request.Err()
	case <-e.done:
		return nil, errStopped
	}
}

// callLua calls an action's function as fn(ctx, args) and returns its first
// result. It runs on the Lua goroutine.
func (e *Engine) callLua(L *lua.LState, fn *lua.LFunction, c pluginCall, args map[string]any) (any, error) {
	if err := L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, e.luaContext(L, c), ViaJSON(L, args)); err != nil {
		return nil, err
	}
	ret := L.Get(-1)
	L.Pop(1)
	return Result(ret)
}
