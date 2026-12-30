package buffers

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func (e *Editor) ToEnd() { e.Line = len(e.Src) - 1; e.Off = len(e.Src[e.Line]) }

func (e *Editor) Empty() bool { return len(e.Src) == 1 && len(e.Src[0]) == 0 }

// PosAt is the source position under a row and column of lines.
func (e *Editor) PosAt(lines []styled.Line, row, col int) Pos {
	if row >= len(lines) || lines[row].Src == 0 {
		return Pos{}
	}
	l := lines[row]
	src := e.Src[l.Src-1]
	if !e.IsRaw(l.Src - 1) {
		return Pos{l.Src - 1, RenderedOff(lines, row, col, src)}
	}
	end := len(src)
	if row+1 < len(lines) && lines[row+1].Src == l.Src {
		end = lines[row+1].Off
	}
	from := max(min(l.Off, len(src)), 0) // a filler row of a diff has Off -1
	end = min(max(end, from), len(src))
	return Pos{l.Src - 1, from + styled.RuneAt(Drawn(src[from:end]), col-l.PrefixWidth())}
}

// Drawn is the runes of a raw row as it shows: a tab is a space.
func Drawn(rs []rune) []rune {
	return []rune(strings.ReplaceAll(string(rs), "\t", " "))
}

// RowCol is where a source position shows in lines.
func (e *Editor) RowCol(lines []styled.Line, p Pos) (int, int) {
	for i, l := range lines {
		if l.Src != p.Line+1 || l.Off > p.Off {
			continue
		}
		if i+1 < len(lines) && lines[i+1].Src == l.Src && lines[i+1].Off > l.Off && lines[i+1].Off <= p.Off {
			continue
		}
		col := l.PrefixWidth()
		if e.IsRaw(p.Line) {
			col += styled.Width(string(Drawn(e.Src[p.Line][l.Off:p.Off])))
		}
		return i, col
	}
	return MetaRows, 0
}

// Back is the position one rune before the cursor, over the end of a line.
func (e *Editor) Back() Pos {
	if e.Off > 0 || e.Line == 0 {
		return Pos{e.Line, max(e.Off-1, 0)}
	}
	return Pos{e.Line - 1, len(e.Src[e.Line-1])}
}

func (e *Editor) Next() Pos {
	if e.Off < len(e.Src[e.Line]) || e.Line == len(e.Src)-1 {
		return Pos{e.Line, min(e.Off+1, len(e.Src[e.Line]))}
	}
	return Pos{e.Line + 1, 0}
}
