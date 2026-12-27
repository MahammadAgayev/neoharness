package tui

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	lua "github.com/yuin/gopher-lua"
)

type uiTimer struct {
	cb     pluginCallback
	turn   string
	ctx    context.Context
	cancel context.CancelFunc
	repeat bool
	ready  chan struct{}
}

func (ui *pluginUI) timer(repeat bool) lua.LGFunction {
	return func(l *lua.LState) int {
		n, fn, opts := float64(l.CheckNumber(1)), l.CheckFunction(2), l.OptTable(3, l.NewTable())
		if opts.RawGetString("side") == lua.LString("server") {
			return 0
		}
		delay := time.Duration(n * float64(time.Second))
		if math.IsNaN(n) || n < 0 || delay < 0 || repeat && delay == 0 {
			return luaapi.Failure(l, errors.New("invalid timer delay"))
		}
		plugin := ui.plugins.Name()
		job := pluginJob{kind: "timer"}
		if ui.waiting != nil && ui.waiting.thread == l {
			plugin, job.view = ui.active, ui.job.view
		}
		if plugin == "" || len(ui.timers) >= 1024 {
			return luaapi.Failure(l, errors.New("cannot start a UI timer here"))
		}
		turn := ""
		if opts.RawGetString("life") == lua.LString("turn") {
			turn = job.view.Turn
			if turn == "" {
				return luaapi.Failure(l, errors.New("no active turn"))
			}
		}
		ctx, cancel := context.WithCancel(ui.ctx)
		t := &uiTimer{cb: pluginCallback{plugin, fn}, turn: turn, ctx: ctx, cancel: cancel, repeat: repeat, ready: make(chan struct{}, 1)}
		ui.timers[t], job.timer = true, t
		go func() {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			for {
				select {
				case <-timer.C:
				case <-ctx.Done():
					return
				}
				select {
				case ui.jobs <- job:
				case <-ctx.Done():
					return
				}
				if !repeat {
					return
				}
				select {
				case <-t.ready:
					timer.Reset(delay)
				case <-ctx.Done():
					return
				}
			}
		}()
		handle := l.NewTable()
		handle.RawSetString("cancel", l.NewFunction(func(*lua.LState) int { ui.stopTimer(t); return 0 }))
		handle.RawSetString("active", l.NewFunction(func(l *lua.LState) int {
			l.Push(lua.LBool(ui.timers[t]))
			return 1
		}))
		l.Push(handle)
		return 1
	}
}

func (ui *pluginUI) stopTimer(t *uiTimer) {
	t.cancel()
	delete(ui.timers, t)
}

func (ui *pluginUI) cancelTimers(turn string) {
	for t := range ui.timers {
		if turn == "" || t.turn == turn {
			ui.stopTimer(t)
		}
	}
}

func (ui *pluginUI) timerDone(t *uiTimer) {
	if t.repeat && ui.timers[t] {
		t.ready <- struct{}{}
	} else {
		ui.stopTimer(t)
	}
}
