package script

import (
	"errors"

	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type journalHost interface {
	PluginJournal(model.PluginTarget, string) error
}

func (e *Engine) luaJournal(l *lua.LState) int {
	args := l.CheckTable(1)
	host, ok := e.h.(journalHost)
	text := optionString(args, "text")
	if !ok || text == "" || e.active.name == "" || e.reading {
		return luaFailure(l, errors.New("journal needs text in a server plugin callback"))
	}
	if err := host.PluginJournal(e.stateTarget(args), text); err != nil {
		return luaFailure(l, err)
	}
	l.Push(lua.LTrue)
	return 1
}
