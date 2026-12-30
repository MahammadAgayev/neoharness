package plugins

import (
	"errors"

	lua "github.com/yuin/gopher-lua"
)

func (e *Engine) luaJournal(l *lua.LState) int {
	args := l.CheckTable(1)
	text := optionString(args, "text")
	if text == "" || e.active.name == "" || e.reading {
		return luaFailure(l, errors.New("journal needs text in a server plugin callback"))
	}
	if err := e.h.PluginJournal(e.stateTarget(args), text); err != nil {
		return luaFailure(l, err)
	}
	l.Push(lua.LTrue)
	return 1
}
