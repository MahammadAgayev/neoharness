package script

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type pluginHandler struct {
	name string
	fn   *lua.LFunction
}

type pluginCall struct {
	model.PluginTarget
	name, origin string
	parent       context.Context
}

func (e *Engine) contextFor(target model.PluginTarget) model.PluginTarget {
	if host, ok := e.h.(interface {
		PluginContext(model.PluginTarget) model.PluginTarget
	}); ok {
		return host.PluginContext(target)
	}
	return target
}

func (c pluginCall) luaContext(l *lua.LState) lua.LValue {
	t := luaapi.ViaJSON(l, c.PluginTarget).(*lua.LTable)
	t.RawSetString("origin", lua.LString(c.origin))
	return t
}

func (e *Engine) pluginName() string {
	if e.plugins != nil && e.plugins.Name() != "" {
		return e.plugins.Name()
	}
	return e.active.name
}

func (e *Engine) withPlugin(c pluginCall, run func() error) error {
	previous := e.active
	e.active = c
	defer func() { e.active = previous }()
	return run()
}

func (e *Engine) firePlugin(ev *model.PluginEvent) {
	if ev.Name == "session.cleared" {
		_ = e.run(func() error {
			e.renderBoard(e.L, ev.PluginTarget)
			return nil
		})
	}
	if ev.Name == "turn.done" {
		for t := range e.timers {
			if t.life == "turn" && t.call.Turn == ev.Turn {
				t.cancel()
			}
		}
	}
	for _, handler := range e.pluginHandlers[ev.Name] {
		c := pluginCall{PluginTarget: ev.PluginTarget, name: handler.name, origin: "event"}
		data := luaapi.ViaJSON(e.L, ev.Data)
		if data == lua.LNil {
			data = e.L.NewTable()
		}
		e.runPlugin(c, handler.fn, []lua.LValue{c.luaContext(e.L), data}, func(_ lua.LValue, err error) {
			if err != nil {
				e.log("plugin %s: on %s: %v", handler.name, ev.Name, err)
			}
		})
	}
}

type pluginStateHost interface {
	PluginState(model.PluginTarget, string, string) (json.RawMessage, error)
	SetPluginState(model.PluginTarget, string, string, string, json.RawMessage) error
}

func optionString(t *lua.LTable, key string) string {
	return lua.LVAsString(t.RawGetString(key))
}

func (e *Engine) luaPrompt(l *lua.LState) int {
	if e.plugins == nil || e.plugins.Name() == "" {
		l.RaiseError("prompt must run while loading a server plugin")
		return 0
	}
	args := l.CheckTable(1)
	text := optionString(args, "text")
	if text == "" {
		l.ArgError(1, "prompt needs text")
		return 0
	}
	roles := []model.Role{model.RoleSession}
	if t, ok := args.RawGetString("roles").(*lua.LTable); ok {
		roles = nil
		for i := 1; i <= t.Len(); i++ {
			role := model.Role(lua.LVAsString(t.RawGetInt(i)))
			if role != model.RoleSession && role != model.RoleCoordinator {
				l.ArgError(1, "prompt roles must be session or coordinator")
				return 0
			}
			roles = append(roles, role)
		}
	}
	for _, role := range roles {
		e.prompts[role] = append(e.prompts[role], text)
	}
	return 0
}

// Prompts returns the loaded plugins' prompt additions, in startup order.
func (e *Engine) Prompts() map[model.Role][]string { return e.prompts }

func (e *Engine) stateTarget(args *lua.LTable) model.PluginTarget {
	target := e.active.PluginTarget
	project, session := optionString(args, "project"), optionString(args, "session")
	if project != "" && project != target.Project {
		target = model.PluginTarget{Project: project, Session: target.Session}
	}
	if session != "" && session != target.Session {
		target = model.PluginTarget{Project: target.Project, Session: session}
	}
	return target
}

func (e *Engine) luaStateGet(l *lua.LState) int {
	args := l.CheckTable(1)
	host, ok := e.h.(pluginStateHost)
	if !ok || e.active.name == "" {
		return luaFailure(l, errors.New("state.get must run in a server plugin handler or action"))
	}
	plugin := optionString(args, "plugin")
	if plugin == "" {
		plugin = e.active.name
	}
	raw, err := host.PluginState(e.stateTarget(args), plugin, optionString(args, "key"))
	if err != nil {
		return luaFailure(l, err)
	}
	var value any
	if raw != nil {
		if err := json.Unmarshal(raw, &value); err != nil {
			return luaFailure(l, err)
		}
	}
	l.Push(luaapi.ToLua(l, value))
	return 1
}

func (e *Engine) luaStateSet(l *lua.LState) int {
	args := l.CheckTable(1)
	host, ok := e.h.(pluginStateHost)
	if !ok || e.active.name == "" || e.readingBoard {
		return luaFailure(l, errors.New("state.set must run in a server plugin handler or action"))
	}
	var raw json.RawMessage
	if value := args.RawGetString("value"); value != lua.LNil {
		var err error
		raw, err = luaapi.Encode(value)
		if err != nil {
			return luaFailure(l, err)
		}
	}
	target := e.stateTarget(args)
	if err := host.SetPluginState(target, e.active.name, optionString(args, "key"), optionString(args, "life"), raw); err != nil {
		return luaFailure(l, err)
	}
	e.renderBoard(l, target)
	l.Push(lua.LTrue)
	return 1
}

func luaFailure(l *lua.LState, err error) int {
	l.Push(lua.LNil)
	l.Push(lua.LString(err.Error()))
	return 2
}

type pluginTimer struct {
	engine *Engine
	call   pluginCall
	life   string
	timer  *time.Timer
	stop   context.CancelFunc
}

func (t *pluginTimer) cancel() {
	t.timer.Stop()
	t.stop()
	delete(t.engine.timers, t)
}

func (e *Engine) luaTimer(repeat bool) lua.LGFunction {
	return func(l *lua.LState) int {
		seconds, fn, opts := float64(l.CheckNumber(1)), l.CheckFunction(2), l.OptTable(3, l.NewTable())
		life, side := optionString(opts, "life"), optionString(opts, "side")
		if side == "tui" {
			return 0
		}
		delay := time.Duration(seconds * float64(time.Second))
		if math.IsNaN(seconds) || seconds < 0 || delay < 0 || repeat && delay == 0 {
			l.ArgError(1, "invalid timer delay")
			return 0
		}
		if e.readingBoard || len(e.timers) >= 1024 {
			return luaFailure(l, errors.New("cannot start a timer here"))
		}
		c := e.active
		c.name, c.origin = e.pluginName(), "timer"
		timerCtx, stop := context.WithCancel(e.ctx)
		if life == "turn" {
			if c.Turn == "" {
				stop()
				return luaFailure(l, errors.New("no active turn"))
			}
			if h, ok := e.h.(interface {
				PluginTurnContext(model.PluginTarget) context.Context
			}); ok {
				turn := h.PluginTurnContext(c.PluginTarget)
				if turn == nil || turn.Err() != nil {
					stop()
					return luaFailure(l, errors.New("ended"))
				}
				detach := context.AfterFunc(turn, stop)
				cancel := stop
				stop = func() { detach(); cancel() }
			}
		}
		c.parent = timerCtx
		t := &pluginTimer{engine: e, call: c, life: life, stop: stop}
		start := time.Now()
		var tick func()
		tick = func() {
			e.later(func() {
				if !e.timers[t] {
					return
				}
				if timerCtx.Err() != nil {
					t.cancel()
					return
				}
				e.runPlugin(c, fn, []lua.LValue{c.luaContext(e.L)}, func(_ lua.LValue, err error) {
					if err != nil {
						e.log("plugin %s: timer: %v", c.name, err)
					}
					if repeat && e.timers[t] {
						t.timer.Reset(delay - time.Since(start)%delay)
					} else {
						t.cancel()
					}
				})
			})
		}
		t.timer = time.AfterFunc(delay, tick)
		e.timers[t] = true
		handle := l.NewTable()
		handle.RawSetString("cancel", l.NewFunction(func(*lua.LState) int { t.cancel(); return 0 }))
		handle.RawSetString("active", l.NewFunction(func(l *lua.LState) int {
			l.Push(lua.LBool(e.timers[t]))
			return 1
		}))
		l.Push(handle)
		return 1
	}
}
