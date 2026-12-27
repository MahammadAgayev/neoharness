package tui

import (
	"math"
	"strings"
)

var noPos = pos{-1, 0}

// promptText is an editor on a prompt's text, the cursor at its end. All of
// it shows as source.
func promptText(text string) *Editor {
	e := newEditor("", text, 0)
	e.shown, e.shownTo = 0, math.MaxInt
	e.toEnd()
	return e
}

func (e *Editor) toEnd() { e.Line = len(e.Src) - 1; e.Off = len(e.Src[e.Line]) }

func (e *Editor) empty() bool { return len(e.Src) == 1 && len(e.Src[0]) == 0 }

// posAt is the source position under a row and column of lines.
func (e *Editor) posAt(lines []Line, row, col int) pos {
	if row >= len(lines) || lines[row].Src == 0 {
		return pos{}
	}
	l := lines[row]
	src := e.Src[l.Src-1]
	if !e.isRaw(l.Src - 1) {
		return pos{l.Src - 1, renderedOff(lines, row, col, src)}
	}
	end := len(src)
	if row+1 < len(lines) && lines[row+1].Src == l.Src {
		end = lines[row+1].Off
	}
	from := max(min(l.Off, len(src)), 0) // a filler row of a diff has Off -1
	end = min(max(end, from), len(src))
	return pos{l.Src - 1, from + runeAt(drawn(src[from:end]), col-l.prefixWidth())}
}

// drawn is the runes of a raw row as it shows: a tab is a space.
func drawn(rs []rune) []rune {
	return []rune(strings.ReplaceAll(string(rs), "\t", " "))
}

// rowCol is where a source position shows in lines.
func (e *Editor) rowCol(lines []Line, p pos) (int, int) {
	for i, l := range lines {
		if l.Src != p.line+1 || l.Off > p.off {
			continue
		}
		if i+1 < len(lines) && lines[i+1].Src == l.Src && lines[i+1].Off > l.Off && lines[i+1].Off <= p.off {
			continue
		}
		col := l.prefixWidth()
		if e.isRaw(p.line) {
			col += width(string(drawn(e.Src[p.line][l.Off:p.off])))
		}
		return i, col
	}
	return metaRows, 0
}

func (a *App) posAt(w *Window, row, col int) pos { return w.Buf.Edit.posAt(a.rows(w), row, col) }

// back is the position one rune before the cursor, over the end of a line.
func (e *Editor) back() pos {
	if e.Off > 0 || e.Line == 0 {
		return pos{e.Line, max(e.Off-1, 0)}
	}
	return pos{e.Line - 1, len(e.Src[e.Line-1])}
}

func (e *Editor) next() pos {
	if e.Off < len(e.Src[e.Line]) || e.Line == len(e.Src)-1 {
		return pos{e.Line, min(e.Off+1, len(e.Src[e.Line]))}
	}
	return pos{e.Line + 1, 0}
}

var promptKeys = map[string]string{"<C-b>": "<Left>", "<C-f>": "<Right>", "<C-a>": "<Home>", "<C-e>": "<End>"}
