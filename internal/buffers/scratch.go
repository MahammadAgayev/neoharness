package buffers

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Scratch is read-only lines that something else made, as a buffer with no
// file in Neovim.
type Scratch struct {
	lines []styled.Line
	// changes are the rows where a change starts, for ]c and [c.
	changes []int
	// wraps breaks the lines at the window's width, as code.
	wraps bool
	// rows are the lines wrapped at rowsW; a key asks for them several times.
	rows  []styled.Line
	rowsW int
}

// NewScratch is lines with the rows where a change starts, for ]c and [c.
func NewScratch(lines []styled.Line, changes []int) *Scratch {
	return &Scratch{lines: lines, changes: changes}
}

func (s *Scratch) SetLines(lines []styled.Line) { s.lines, s.rows = lines, nil }

func (s *Scratch) Lines(w int, _ *styled.Theme, _ int) []styled.Line {
	if !s.wraps {
		return s.lines
	}
	if s.rows == nil || s.rowsW != w {
		s.rows, s.rowsW = nil, w
		for _, l := range s.lines {
			s.rows = append(s.rows, wrapCode(l, w)...)
		}
	}
	return s.rows
}

func (s *Scratch) Live() bool        { return false }
func (s *Scratch) Toggle(int) bool   { return false }
func (s *Scratch) ChangeRows() []int { return s.changes }

// Plugin is the lines of a plugin: a buffer it opened, or a view of one of
// its widgets.
type Plugin struct {
	Scratch
	// UI is what ui.buffer gave; nil for a view.
	UI *protocol.UIBuffer
	// View is the widget's command.
	View string
}

// RowOf is the row where line i starts when the lines wrap at w.
func (s *Scratch) RowOf(i, w int) int {
	row := 0
	for _, l := range s.lines[:i] {
		row += len(wrapCode(l, w))
	}
	return row
}

// wrapCode breaks a line of code at the window's width and keeps its spaces,
// so a change at its end shows too.
func wrapCode(l styled.Line, w int) []styled.Line {
	pre := l.PrefixWidth()
	// The second row starts under the code, after the + or the -.
	rest := []styled.Span{{Text: strings.Repeat(" ", pre+1)}}
	room := max(w-pre, 8)
	out := []styled.Line{l}
	out[0].Spans = nil
	used := 0
	for _, s := range l.Spans {
		for _, r := range s.Text {
			rw := styled.Width(string(r))
			if used+rw > room {
				next := l
				next.Prefix, next.Spans, next.Wrapped = rest, nil, true
				out, used, room = append(out, next), 0, max(w-pre-1, 8)
			}
			cur := &out[len(out)-1]
			if k := len(cur.Spans) - 1; k >= 0 && cur.Spans[k].Style == s.Style {
				cur.Spans[k].Text += string(r)
			} else {
				cur.Spans = append(cur.Spans, styled.Span{Text: string(r), Style: s.Style})
			}
			used += rw
		}
	}
	return out
}
