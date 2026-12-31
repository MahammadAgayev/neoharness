package editor

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// --- motions ---

func (ed *Editor) Line(w *Window) styled.Line {
	lines := ed.Rows(w)
	if w.Cur >= 0 && w.Cur < lines.Len() {
		return lines.At(w.Cur)
	}
	return styled.Line{}
}

func (ed *Editor) TextWidth(w *Window) int {
	tw := max(w.Rect.W-1-RailWidth(w), 8)
	// textwidth counts the text, not the 2-column gutter of a chat or the
	// margin of a file.
	if w.Buf.Kind == buffers.KindChat || w.Buf.Edit() != nil {
		if limit := ed.host.TextWidth(); limit > 0 {
			tw = min(tw, limit+2)
		}
	}
	return tw
}

func (ed *Editor) LineCount(w *Window) int { return ed.Rows(w).Len() }

// Rows are the rows the cursor moves over: the prompt's while it is there.
func (ed *Editor) Rows(w *Window) ScreenRows {
	if w.InPrompt {
		ed.FitPrompt(w)
		return ScreenRows{Text: ed.PromptRows(w, ed.TextWidth(w))}
	}
	return w.DisplayLines(ed.TextWidth(w), ed.Th, ed.Spin)
}

func (ed *Editor) MoveTo(w *Window, i int) {
	n := ed.LineCount(w)
	// k above the prompt goes back to the transcript; j below the
	// transcript goes into the prompt, as the prompt ends the buffer.
	if w.InPrompt {
		// A selection in the prompt stays in it.
		if i < 0 && ed.Mode == ModeVisual {
			i = 0
		}
		if i < 0 {
			ed.LeavePrompt(w)
			ed.MoveTo(w, ed.LineCount(w)+i)
			return
		}
		w.Cur = min(i, n-1)
		ed.ClampCol(w)
		return
	}
	if i >= n && n > 0 && w.Buf.Prompt() != nil && ed.Mode == ModeNormal {
		w.Cur = n - 1
		ed.EnterPrompt(w)
		ed.MoveTo(w, i-n)
		return
	}
	w.Cur = max(min(i, n-1), 0)
	if w.Buf.Edit() != nil {
		w.Cur = max(w.Cur, buffers.MetaRows)
	}
	w.Follow = w.Cur >= n-1
	ed.ClampCol(w)
}

func (ed *Editor) Move(w *Window, d int) { ed.MoveTo(w, w.Cur+d) }

// Center puts the cursor line in the middle of the window, as zz does.
func Center(w *Window) { w.Top = max(w.Cur-w.TextH/2, 0) }

// goLine goes to line n: of the text in a file, which has other rows around
// it, and of the screen elsewhere.
func (ed *Editor) goLine(w *Window, n int) {
	e := w.Buf.Edit()
	if e == nil {
		ed.MoveTo(w, n-1)
		return
	}
	line := e.Move("G", n).Line
	ed.goTo(w, buffers.Pos{Line: line, Off: buffers.FirstNonBlank(e.Src[line])})
}

func (ed *Editor) GoEnd(w *Window, n int) {
	if n > 0 {
		ed.LeavePrompt(w)
		ed.goLine(w, n)
		return
	}
	// The last line of a chat is the prompt's.
	if w.Buf.Prompt() != nil && ed.Mode == ModeNormal {
		ed.EnterPrompt(w)
	}
	ed.MoveTo(w, ed.LineCount(w)-1)
	w.Follow = true
}

func (ed *Editor) ClampCol(w *Window) {
	l := ed.Line(w)
	lw := l.PrefixWidth() + styled.Width(l.Text())
	w.Col = max(min(w.Col, lw-1), 0)
	// The cursor sits on the first column of a wide character.
	rs := []rune(strings.Repeat(" ", l.PrefixWidth()) + l.Text())
	w.Col = styled.Width(string(rs[:styled.RuneAt(rs, w.Col)]))
	// In a file and in the prompt the margin is not text.
	if w.Buf.Edit() != nil || w.InPrompt {
		w.Col = max(w.Col, l.PrefixWidth())
	}
}

// mark is m{a-z}, '{a-z} and `{a-z}: set a mark in the buffer, go to its
// line, or to its place. The marks ' and ` are where the last jump started.
func (ed *Editor) mark(m string, r rune) {
	w := ed.Cur
	b := w.Buf
	if b.Marks == nil {
		b.Marks = map[rune][2]int{}
	}
	// A Markdown file's rows move as its lines show raw or rendered, so its
	// marks are places in the source.
	if e := b.Edit(); e != nil {
		ed.FromWindow(w)
		p, ok := b.Marks[r]
		switch {
		case m == "m" && r >= 'a' && r <= 'z':
			b.Marks[r] = [2]int{e.Line, e.Off}
		case m == "m":
		case r != '`' && r != '\'' && !ok:
			ed.host.Notify("mark not set", ed.Th.Fg3)
		default:
			if r == '`' || r == '\'' {
				p, ok = b.Marks['\'']
				if !ok {
					return
				}
			}
			b.Marks['\''] = [2]int{e.Line, e.Off}
			e.Line, e.Off = p[0], p[1]
			if m == "'" {
				e.Off = buffers.FirstNonBlank(e.Src[min(p[0], len(e.Src)-1)])
			}
			e.Shown = min(p[0], len(e.Src)-1)
			e.ShownTo = e.Shown
			ed.ToWindow(w)
		}
		return
	}
	if m == "m" {
		if r >= 'a' && r <= 'z' {
			b.Marks[r] = [2]int{w.Cur, w.Col}
		}
		return
	}
	if r == '`' {
		r = '\''
	}
	p, ok := b.Marks[r]
	if !ok {
		ed.host.Notify("mark not set", ed.Th.Fg3)
		return
	}
	b.Marks['\''] = [2]int{w.Cur, w.Col}
	ed.MoveTo(w, p[0])
	w.Follow = false
	if m == "`" {
		w.Col = p[1]
	} else {
		w.Col = ed.Line(w).PrefixWidth()
	}
	ed.ClampCol(w)
}

func (ed *Editor) nextMsg(w *Window, d int) {
	lines := w.Buf.Lines(ed.TextWidth(w), ed.Th, ed.Spin)
	i := w.Cur
	for d != 0 {
		step := 1
		if d < 0 {
			step = -1
		}
		j := i + step
		for j >= 0 && j < len(lines) && !lines[j].Msg {
			j += step
		}
		if j < 0 || j >= len(lines) {
			break
		}
		i = j
		d -= step
	}
	ed.MoveTo(w, i)
}

// RailWidth is the left gutter of a Markdown window, where the outline rail
// goes. Narrow windows keep their columns for the text.
func RailWidth(w *Window) int {
	if w.Buf.Edit() == nil || w.Buf.Edit().Plain() || w.Buf.Edit().InDiff() || w.Rect.W < 60 {
		return 0
	}
	return 5
}

// Settle keeps a file window's cursor on its place in the source after
// a key. The rows change when another line turns raw; the Visual start moves
// with them. In Insert the editor's cursor is the true place, as the keys
// move it in the source.
func (ed *Editor) Settle(w *Window) {
	e := w.Buf.Edit()
	if e == nil || e.InDiff() || ed.Pasting {
		return
	}
	p := e.Cursor()
	if ed.Mode != ModeInsert {
		p = ed.PosAt(w, w.Cur, w.Col)
	}
	if from, to, _ := ed.shown(w, p); from != e.Shown || to != e.ShownTo {
		ed.goTo(w, p)
	}
}

// shown is the lines of a file that show raw with the cursor at p: its own,
// and in Visual those up to v, where the selection started.
func (ed *Editor) shown(w *Window, p buffers.Pos) (from, to int, v buffers.Pos) {
	if w.Vmode == 0 {
		return p.Line, p.Line, v
	}
	v = ed.PosAt(w, w.VLine, w.VCol)
	return min(p.Line, v.Line), max(p.Line, v.Line), v
}

// goTo moves the cursor to p, a place in the text. The rows of a file move as
// its lines show raw or rendered, so the selection's start moves with them.
func (ed *Editor) goTo(w *Window, p buffers.Pos) {
	e := ed.editing(w)
	from, to, v := ed.shown(w, p)
	if !w.InPrompt {
		e.Shown, e.ShownTo = from, to
	}
	e.Line, e.Off = p.Line, p.Off
	ed.ToWindow(w)
	if w.Vmode != 0 {
		w.VLine, w.VCol = e.RowCol(ed.Rows(w).Text, v)
	}
}
