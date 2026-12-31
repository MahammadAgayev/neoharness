package lua

import (
	"errors"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	lua "github.com/yuin/gopher-lua"
)

func (e *Engine) luaAsk(l *lua.LState) int {
	if e.waiting == nil || e.waiting.thread != l || e.reading {
		return failure(l, errors.New("session.ask must run in a server plugin action, event or timer"))
	}
	args := l.CheckTable(1)
	var fields map[string]scripting.Field
	if t, ok := args.RawGetString("schema").(*lua.LTable); ok {
		fields = schemaFields(t)
	}
	var seconds *float64
	if n, ok := args.RawGetString("timeout").(lua.LNumber); ok {
		seconds = new(float64)
		*seconds = float64(n)
	}
	q, err := scripting.NewQuestion(e.stateTarget(args), optionString(args, "prompt"), fields, seconds)
	if err != nil {
		return failure(l, err)
	}
	plugin := e.active.name
	wait := e.waiting
	wait.release()
	answer, err := e.api.Ask(wait.parent(), plugin, q)
	wait.acquire()
	if err != nil {
		code := err.Error()
		switch code {
		case "unavailable", "busy", "ended", "timeout", "invalid":
			return failure(l, err)
		default:
			l.Push(lua.LNil)
			l.Push(lua.LString("failed"))
			l.Push(lua.LString(code))
			return 3
		}
	}
	l.Push(ToLua(l, answer))
	return 1
}
