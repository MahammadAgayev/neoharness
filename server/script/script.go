// Package script runs init.lua in the server: the actions it makes, the
// signals it hooks and the built-in actions, so they work with no TUI open
// and from the shell. One goroutine owns the Lua state; gopher-lua is not
// safe to share.
package script

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

// Limit is how long one Lua call may run. A slow action must not hold up
// the others, so a script waits with neoharness.system and neoharness.defer.
const Limit = 5 * time.Second

// Source is a Lua file to run: defaults.lua, then init.lua.
type Source struct{ Name, Text string }

type luaAction struct {
	model.Action
	fn *lua.LFunction
}

// Engine runs actions and signal handlers.
type Engine struct {
	h        Server
	log      func(format string, args ...any)
	builtins map[string]builtin
	jobs     chan func()
	done     chan struct{}
	stopOnce sync.Once
	// ctx ends with Close, and with it the commands of neoharness.system.
	ctx    context.Context
	cancel context.CancelFunc
	limit  time.Duration

	mu      sync.Mutex
	actions map[string]luaAction

	// Touched only on the Lua goroutine.
	L        *lua.LState
	handlers map[string][]*lua.LFunction
}

// New runs the sources and starts the Lua goroutine. A Lua error in a
// source is returned and the engine still runs, with what loaded before it.
func New(h Server, log func(string, ...any), srcs ...Source) (*Engine, error) {
	e := &Engine{h: h, log: log, limit: Limit, jobs: make(chan func(), 64), done: make(chan struct{}),
		actions: map[string]luaAction{}, handlers: map[string][]*lua.LFunction{}}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.builtins = builtins(h)
	e.L = lua.NewState()
	e.api()
	var errs []error
	for _, s := range srcs {
		if err := e.run(func() error { return e.L.DoString(s.Text) }); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
		}
	}
	go e.loop()
	go e.watch()
	return e, errors.Join(errs...)
}

// Close stops the Lua goroutine; calls after it fail.
func (e *Engine) Close() {
	e.stopOnce.Do(func() { e.cancel(); close(e.done) })
}

func (e *Engine) loop() {
	defer e.L.Close()
	for {
		select {
		case job := <-e.jobs:
			job()
		case <-e.done:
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
		return errors.New("the script engine stopped")
	}
	select {
	case err := <-errc:
		return err
	case <-e.done:
		return errors.New("the script engine stopped")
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
func (e *Engine) run(fn func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), e.limit)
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
		return fmt.Errorf("stopped after %s; wait with neoharness.system or neoharness.defer", e.limit)
	}
	return err
}

// Actions lists every action, built-in and made, by name.
func (e *Engine) Actions() []model.Action {
	var out []model.Action
	for _, b := range e.builtins {
		out = append(out, b.Action)
	}
	out = append(out, model.UIActions...)
	e.mu.Lock()
	for _, a := range e.actions {
		out = append(out, a.Action)
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b model.Action) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Call runs an action and returns its result.
func (e *Engine) Call(c Ctx, name string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if b, ok := e.builtins[name]; ok {
		if err := model.CheckArgs(name, b.Args, args); err != nil {
			return nil, err
		}
		return b.fn(c, args)
	}
	e.mu.Lock()
	a, ok := e.actions[name]
	e.mu.Unlock()
	switch {
	case !ok && strings.HasPrefix(name, "ui."):
		return nil, fmt.Errorf("%s runs in a TUI", name)
	case !ok:
		return nil, fmt.Errorf("no action %q; neoharness actions lists them", name)
	case a.Where == "tui":
		return nil, fmt.Errorf("%s runs in a TUI", name)
	}
	if err := model.CheckArgs(name, a.Args, args); err != nil {
		return nil, err
	}
	var out any
	err := e.onLua(func() error {
		return e.run(func() error {
			var err error
			out, err = e.callLua(a.fn, c, args)
			return err
		})
	})
	return out, err
}

// callLua calls an action's function as fn(ctx, args) and returns its first
// result. It runs on the Lua goroutine.
func (e *Engine) callLua(fn *lua.LFunction, c Ctx, args map[string]any) (any, error) {
	L := e.L
	if err := L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, luaapi.ViaJSON(L, c), luaapi.ViaJSON(L, args)); err != nil {
		return nil, err
	}
	ret := L.Get(-1)
	L.Pop(1)
	return luaapi.ToGo(ret), nil
}
