package plugins

import (
	"errors"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	lua "github.com/yuin/gopher-lua"
)

func (e *Engine) luaExec(l *lua.LState) int {
	w := e.waiting
	if w == nil || w.thread != l || e.reading {
		return luaFailure(l, errors.New("exec needs a server callback"))
	}
	return luaapi.Exec(l, w.parent(), func(run func()) {
		w.release()
		defer w.acquire()
		run()
	})
}
