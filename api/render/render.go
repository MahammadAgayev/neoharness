// Package render runs a plugin's renderer: a Lua file that turns the lines of
// a file into marks. It has a Lua state of its own, with no neoharness API,
// so a TUI can draw with it when the server is busy or gone.
package render

import (
	"context"
	"errors"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// limit stops a renderer that does not end.
const limit = time.Second

// Mark is one mark on a line; plugins/markdown.lua says what each field does.
type Mark struct {
	Col, Stop        int
	Hide             bool
	Group, URL       string
	Head             int
	Code             *string
	Text, Lead, Rest []Span
	Rows             [][]Span
	Below            []Span
}

type Span struct {
	Text, Group, URL string
	Bold             bool
}

// Line is the marks of one line. A line that did not change is the same
// pointer as in the call before.
type Line struct{ Marks []Mark }

type Renderer struct {
	l     *lua.LState
	marks lua.LValue
	last  map[*lua.LTable]*Line
}

// Is tells whether a plugin file returned a renderer, and for which file type.
func Is(v lua.LValue) (ft string, ok bool) {
	t, _ := v.(*lua.LTable)
	if t == nil {
		return "", false
	}
	name, named := t.RawGetString("ft").(lua.LString)
	_, draws := t.RawGetString("marks").(*lua.LFunction)
	return string(name), named && draws
}

// New loads a renderer. width measures text in cells.
func New(source string, width func(string) int) (*Renderer, error) {
	l := lua.NewState(lua.Options{SkipOpenLibs: true})
	for name, open := range map[string]lua.LGFunction{
		lua.BaseLibName: lua.OpenBase, lua.TabLibName: lua.OpenTable,
		lua.StringLibName: lua.OpenString, lua.MathLibName: lua.OpenMath,
	} {
		l.Push(l.NewFunction(open))
		l.Push(lua.LString(name))
		l.Call(1, 0)
	}
	fn, err := l.Load(strings.NewReader(source), "renderer")
	if err == nil {
		err = l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true})
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	if _, ok := Is(l.Get(-1)); !ok {
		l.Close()
		return nil, errors.New("a renderer returns a table with ft and marks")
	}
	t := l.Get(-1).(*lua.LTable)
	t.RawSetString("width", l.NewFunction(func(l *lua.LState) int {
		l.Push(lua.LNumber(width(l.CheckString(1))))
		return 1
	}))
	return &Renderer{l: l, marks: t.RawGetString("marks")}, nil
}

func (r *Renderer) Close() { r.l.Close() }

// Marks returns the marks of each line, for a view of width cells.
func (r *Renderer) Marks(lines []string, width int) ([]*Line, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	r.l.SetContext(ctx)
	in := r.l.CreateTable(len(lines), 0)
	for _, s := range lines {
		in.Append(lua.LString(s))
	}
	if err := r.l.CallByParam(lua.P{Fn: r.marks, NRet: 1, Protect: true}, in, lua.LNumber(width)); err != nil {
		return nil, err
	}
	rows, ok := r.l.Get(-1).(*lua.LTable)
	r.l.Pop(1)
	if !ok {
		return nil, errors.New("marks returned no table")
	}
	last := make(map[*lua.LTable]*Line, len(lines))
	out := make([]*Line, len(lines))
	for i, s := range lines {
		t, ok := rows.RawGetInt(i + 1).(*lua.LTable)
		if !ok {
			out[i] = &Line{}
			continue
		}
		line := last[t]
		if line == nil {
			line = r.last[t]
		}
		if line == nil {
			line = readLine(t, len(s))
		}
		out[i], last[t] = line, line
	}
	r.last = last
	return out, nil
}

func readLine(t *lua.LTable, size int) *Line {
	line := &Line{}
	for i := 1; i <= t.Len(); i++ {
		m, ok := t.RawGetInt(i).(*lua.LTable)
		if !ok {
			continue
		}
		at := func(k string) int {
			n, _ := m.RawGetString(k).(lua.LNumber)
			return min(max(int(n), 0), size)
		}
		text := func(k string) string {
			s, _ := m.RawGetString(k).(lua.LString)
			return string(s)
		}
		mark := Mark{Col: at("col"), Hide: lua.LVAsBool(m.RawGetString("hide")), Group: text("hl"), URL: text("url"),
			Text: spans(m.RawGetString("text")), Lead: spans(m.RawGetString("lead")), Rest: spans(m.RawGetString("rest")),
			Below: spans(m.RawGetString("below"))}
		mark.Stop = max(at("stop"), mark.Col)
		if n, ok := m.RawGetString("head").(lua.LNumber); ok {
			mark.Head = int(n)
		}
		if lang, ok := m.RawGetString("code").(lua.LString); ok {
			s := string(lang)
			mark.Code = &s
		}
		if rows, ok := m.RawGetString("rows").(*lua.LTable); ok {
			mark.Rows = [][]Span{}
			for j := 1; j <= rows.Len(); j++ {
				mark.Rows = append(mark.Rows, spans(rows.RawGetInt(j)))
			}
		}
		line.Marks = append(line.Marks, mark)
	}
	return line
}

// spans is nil only when v is no table.
func spans(v lua.LValue) []Span {
	t, ok := v.(*lua.LTable)
	if !ok {
		return nil
	}
	out := []Span{}
	for i := 1; i <= t.Len(); i++ {
		s, ok := t.RawGetInt(i).(*lua.LTable)
		if !ok {
			continue
		}
		str := func(v lua.LValue) string { s, _ := v.(lua.LString); return string(s) }
		out = append(out, Span{lua.LVAsString(s.RawGetInt(1)), str(s.RawGetInt(2)), str(s.RawGetString("url")), lua.LVAsBool(s.RawGetString("bold"))})
	}
	return out
}
