package script

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

// helpers are what a script waits and hooks with: on, system and defer.
func (e *Engine) helpers() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"on": e.luaOn,
		"system": func(l *lua.LState) int {
			t := l.CheckTable(1)
			var argv []string
			for i := 1; i <= t.Len(); i++ {
				argv = append(argv, t.RawGetInt(i).String())
			}
			if len(argv) == 0 {
				l.ArgError(1, "a command: { \"say\", \"done\" }")
			}
			e.system(argv, l.OptFunction(2, nil))
			return 0
		},
		"defer": func(l *lua.LState) int {
			ms, fn := l.CheckInt(1), l.CheckFunction(2)
			time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
				e.later(func() {
					if err := e.run(func() error { return e.L.CallByParam(lua.P{Fn: fn, Protect: true}) }); err != nil {
						e.log("init.lua: defer: %v", err)
					}
				})
			})
			return 0
		},
	}
}

// luaOn is neoharness.on(signal, fn).
func (e *Engine) luaOn(l *lua.LState) int {
	name, fn := l.CheckString(1), l.CheckFunction(2)
	if !slices.Contains(model.Signals, name) {
		l.ArgError(1, fmt.Sprintf("the signals are %s, not %q", strings.Join(model.Signals, ", "), name))
	}
	e.handlers[name] = append(e.handlers[name], fn)
	return 0
}

// watch turns server updates into signals for the handlers.
func (e *Engine) watch() {
	var tr model.SignalTracker
	ch, stop := e.h.Subscribe()
	defer stop()
	for _, w := range e.h.Workspaces() {
		if vs, err := e.h.Sessions(w.Name); err == nil {
			tr.Seed(w.Name, vs)
		}
	}
	for {
		select {
		case u, ok := <-ch:
			if !ok {
				return
			}
			// This one goroutine queues the signals, so handlers see them in
			// the order they happened.
			sigs := tr.Next(u)
			if len(sigs) == 0 {
				continue
			}
			select {
			case e.jobs <- func() {
				for _, s := range sigs {
					e.fire(s)
				}
			}:
			case <-e.done:
				return
			}
		case <-e.done:
			return
		}
	}
}

// fire calls a signal's handlers, on the Lua goroutine. One that fails is
// logged and the others still run.
func (e *Engine) fire(s model.Signal) {
	for _, fn := range e.handlers[s.Name] {
		err := e.run(func() error {
			return e.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}, luaapi.ViaJSON(e.L, s))
		})
		if err != nil {
			e.log("init.lua: on %s: %v", s.Name, err)
		}
	}
}

// system runs a command off the Lua goroutine and calls cb with its result
// on it.
func (e *Engine) system(argv []string, cb *lua.LFunction) {
	go func() {
		cmd := exec.CommandContext(e.ctx, argv[0], argv[1:]...)
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		switch {
		case errors.As(err, &ee):
			code = ee.ExitCode()
		case err != nil:
			code, errOut = -1, strings.Builder{}
			errOut.WriteString(err.Error())
		}
		if cb == nil {
			if err != nil {
				e.log("init.lua: system %s: %v", argv[0], err)
			}
			return
		}
		res := map[string]any{"code": code, "stdout": out.String(), "stderr": errOut.String()}
		e.later(func() {
			if err := e.run(func() error {
				return e.L.CallByParam(lua.P{Fn: cb, NRet: 0, Protect: true}, luaapi.ViaJSON(e.L, res))
			}); err != nil {
				e.log("init.lua: system %s: %v", argv[0], err)
			}
		})
	}()
}
