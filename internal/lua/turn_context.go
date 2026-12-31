package lua

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	lua "github.com/yuin/gopher-lua"
)

const turnContextLimit = 64 << 10

func (e *Engine) luaTurnContext(l *lua.LState) int {
	if !e.rec.Loading {
		l.RaiseError("turn.context only works while loading init.lua or a plugin")
	}
	e.turnContext = append(e.turnContext, pluginHandler{name: e.pluginName(), fn: l.CheckFunction(1)})
	return 0
}

// TurnContext collects notes in registration order. The turn owns request,
// which carries both its cancellation and the shared deadline.
func (e *Engine) TurnContext(request context.Context, target protocol.PluginTarget) []string {
	if len(e.turnContext) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(request)
	defer cancel()
	detach := context.AfterFunc(e.ctx, cancel)
	defer detach()
	var notes []string
	for _, handler := range e.turnContext {
		text, err := e.turnNote(ctx, target, handler)
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				e.log.Warn("turn context timed out", "plugin", handler.name, "project", target.Project, "session", target.Session)
			}
			return nil
		}
		if err != nil {
			e.log.Error("turn context failed", "plugin", handler.name, "project", target.Project, "session", target.Session, "error", err)
		} else if text != "" {
			notes = append(notes, text)
		}
	}
	return notes
}

func (e *Engine) turnNote(ctx context.Context, target protocol.PluginTarget, handler pluginHandler) (string, error) {
	result := make(chan outcome, 1)
	job := func() {
		if ctx.Err() != nil {
			return
		}
		call := pluginCall{PluginTarget: target, name: handler.name, origin: "turn.context", parent: ctx}
		e.runPlugin(call, handler.fn, []lua.LValue{e.luaContext(e.L, call)}, func(value lua.LValue, err error) {
			var text string
			if err == nil && value != lua.LNil {
				if s, ok := value.(lua.LString); !ok {
					err = errors.New("expected text or nil")
				} else if len(s) > turnContextLimit {
					err = fmt.Errorf("text exceeds %d bytes", turnContextLimit)
				} else {
					text = strings.TrimSpace(string(s))
				}
			}
			result <- outcome{text, err}
		})
	}
	select {
	case e.jobs <- job:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case r := <-result:
		return r.value.(string), r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
