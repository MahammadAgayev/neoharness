package tui

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Scratch is read-only lines that something else made, as a buffer with no
// file in Neovim.
type Scratch struct {
	lines []Line
	// changes are the rows where a change starts, for ]c and [c.
	changes []int
	// wraps breaks the lines at the window's width, as code.
	wraps bool
}

func (s *Scratch) SetLines(lines []Line) { s.lines = lines }

func (s *Scratch) Lines(w int, _ *Theme, _ int) []Line {
	if !s.wraps {
		return s.lines
	}
	var out []Line
	for _, l := range s.lines {
		out = append(out, wrapCode(l, w)...)
	}
	return out
}

func (s *Scratch) Live() bool        { return false }
func (s *Scratch) Toggle(int) bool   { return false }
func (s *Scratch) changeRows() []int { return s.changes }

// Plugin is the lines of a plugin: a buffer it opened, or a view of one of
// its widgets.
type Plugin struct {
	Scratch
	// ui is what ui.buffer gave; nil for a view.
	ui *protocol.UIBuffer
	// view is the widget's command.
	view string
}

// rowOf is the row where line i starts when the lines wrap at w.
func (s *Scratch) rowOf(i, w int) int {
	row := 0
	for _, l := range s.lines[:i] {
		row += len(wrapCode(l, w))
	}
	return row
}

// wrapCode breaks a line of code at the window's width and keeps its spaces,
// so a change at its end shows too.
func wrapCode(l Line, w int) []Line {
	pre := l.prefixWidth()
	// The second row starts under the code, after the + or the -.
	rest := []Span{{Text: strings.Repeat(" ", pre+1)}}
	room := max(w-pre, 8)
	out := []Line{l}
	out[0].Spans = nil
	used := 0
	for _, s := range l.Spans {
		for _, r := range s.Text {
			rw := width(string(r))
			if used+rw > room {
				next := l
				next.Prefix, next.Spans = rest, nil
				out, used, room = append(out, next), 0, max(w-pre-1, 8)
			}
			cur := &out[len(out)-1]
			if k := len(cur.Spans) - 1; k >= 0 && cur.Spans[k].Style == s.Style {
				cur.Spans[k].Text += string(r)
			} else {
				cur.Spans = append(cur.Spans, Span{string(r), s.Style})
			}
			used += rw
		}
	}
	return out
}
