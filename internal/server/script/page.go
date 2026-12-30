package script

import (
	"errors"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/rivo/uniseg"
	lua "github.com/yuin/gopher-lua"
)

// maxPageRows keeps a page a page: a TUI holds and styles all of it.
const maxPageRows = 2000

// luaPage is ui.page{ name, title, rows }: a read-only page in the window of
// the TUI that called. A row is spans, as a widget's, and can have a state
// and enter = { cmd = } or { notify = }, which <CR> on it runs.
func (e *Engine) luaPage(l *lua.LState) int {
	opts := l.CheckTable(1)
	page := protocol.UIPage{Name: optionString(opts, "name"), Title: optionString(opts, "title")}
	rows, ok := opts.RawGetString("rows").(*lua.LTable)
	if !validCommand(page.Name) || !ok {
		return luaFailure(l, errors.New("ui.page needs a name and rows"))
	}
	for i := 1; i <= min(maxPageRows, rows.Len()); i++ {
		t, ok := rows.RawGetInt(i).(*lua.LTable)
		if !ok {
			return luaFailure(l, errors.New("a row of ui.page is a list of spans"))
		}
		row := protocol.UIPageRow{Spans: widgetRow(t), State: protocol.State(optionString(t, "state"))}
		if enter, ok := t.RawGetString("enter").(*lua.LTable); ok {
			row.Enter = &protocol.UIEffect{Cmd: optionString(enter, "cmd"), Notice: optionString(enter, "notify")}
		}
		page.Rows = append(page.Rows, row)
	}
	return e.effect(l, "ui.page", protocol.UIEffect{Page: &page})
}

// luaWidth is ui.width(text): its cells in a terminal, to line columns up.
func luaWidth(l *lua.LState) int {
	l.Push(lua.LNumber(uniseg.StringWidth(l.CheckString(1))))
	return 1
}

// luaTime is time(text): the seconds, as os.time gives, of a time in the
// data of an action.
func luaTime(l *lua.LState) int {
	at, err := time.Parse(time.RFC3339Nano, l.CheckString(1))
	if err != nil {
		return luaFailure(l, err)
	}
	l.Push(lua.LNumber(float64(at.UnixMilli()) / 1000))
	return 1
}
