package plugins

import (
	"errors"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/rivo/uniseg"
	lua "github.com/yuin/gopher-lua"
)

// maxBufferLines is the most a buffer has: a TUI holds and styles all of it.
const maxBufferLines = 2000

// luaBuffer is ui.buffer, which opens a buffer in the window of the TUI that
// called: { file, line } a file, and { name, title, lines } a read-only one. A line is spans, as a widget's, and can have a state
// and enter = { cmd = } or { notify = }, which <CR> on it runs.
func (e *Engine) luaBuffer(l *lua.LState) int {
	opts := l.CheckTable(1)
	if file := optionString(opts, "file"); file != "" {
		return e.openFile(l, "ui.buffer", file)
	}
	buf := protocol.UIBuffer{Name: optionString(opts, "name"), Title: optionString(opts, "title")}
	lines, ok := opts.RawGetString("lines").(*lua.LTable)
	if !validCommand(buf.Name) || !ok {
		return luaFailure(l, errors.New("ui.buffer needs a file, or a name and lines"))
	}
	for i := 1; i <= min(maxBufferLines, lines.Len()); i++ {
		t, ok := lines.RawGetInt(i).(*lua.LTable)
		if !ok {
			return luaFailure(l, errors.New("a line of ui.buffer is a list of spans"))
		}
		line := protocol.UILine{Spans: widgetRow(t), State: protocol.State(optionString(t, "state"))}
		if enter, ok := t.RawGetString("enter").(*lua.LTable); ok {
			line.Enter = &protocol.UIEffect{Cmd: optionString(enter, "cmd"), Notice: optionString(enter, "notify")}
		}
		buf.Lines = append(buf.Lines, line)
	}
	return e.effect(l, "ui.buffer", protocol.UIEffect{Buffer: &buf})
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
