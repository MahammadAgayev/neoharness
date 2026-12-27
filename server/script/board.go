package script

import (
	"errors"
	"maps"
	"slices"

	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type boardHost interface {
	SetPluginBoard(model.PluginTarget, string, string)
	PluginJournal(model.PluginTarget, string, bool) error
}

func (e *Engine) luaBoard(l *lua.LState) int {
	if e.plugins.Name() == "" {
		l.RaiseError("board must be registered at startup")
	}
	e.boards[e.plugins.Name()] = l.CheckFunction(1)
	return 0
}

func (e *Engine) luaJournal(l *lua.LState) int {
	args := l.CheckTable(1)
	host, ok := e.h.(boardHost)
	text := optionString(args, "text")
	if !ok || text == "" || e.active.name == "" || e.readingBoard {
		return luaFailure(l, errors.New("journal needs text in a server plugin callback"))
	}
	if err := host.PluginJournal(e.stateTarget(args), text, lua.LVAsBool(args.RawGetString("summary"))); err != nil {
		return luaFailure(l, err)
	}
	l.Push(lua.LTrue)
	return 1
}

func (e *Engine) renderBoard(l *lua.LState, target model.PluginTarget) {
	host, ok := e.h.(boardHost)
	if !ok || len(e.boards) == 0 {
		return
	}
	e.readingBoard = true
	defer func() { e.readingBoard = false }()
	for _, name := range slices.Sorted(maps.Keys(e.boards)) {
		call := pluginCall{PluginTarget: target, name: name, origin: "board"}
		text := ""
		err := e.withPlugin(call, func() error {
			if err := l.CallByParam(lua.P{Fn: e.boards[name], NRet: 1, Protect: true}, call.luaContext(l)); err != nil {
				return err
			}
			text = lua.LVAsString(l.Get(-1))
			l.Pop(1)
			return nil
		})
		if err != nil {
			e.log("plugin %s: board: %v", name, err)
		}
		host.SetPluginBoard(target, name, text)
	}
}
