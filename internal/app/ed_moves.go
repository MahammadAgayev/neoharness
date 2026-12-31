package app

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// --- motions ---

func (a *Editor) line(w *Window) styled.Line {
	lines := a.rows(w)
	if w.Cur >= 0 && w.Cur < lines.len() {
		return lines.at(w.Cur)
	}
	return styled.Line{}
}

func (a *Editor) textWidth(w *Window) int {
	tw := max(w.rect.W-1-railWidth(w), 8)
	// textwidth counts the text, not the 2-column gutter of a chat or the
	// margin of a file.
	if w.Buf.Kind == buffers.KindChat || w.Buf.Edit() != nil {
		if limit := a.host.TextWidth(); limit > 0 {
			tw = min(tw, limit+2)
		}
	}
	return tw
}

func (a *Editor) lineCount(w *Window) int { return a.rows(w).len() }

// rows are the rows the cursor moves over: the prompt's while it is there.
func (a *Editor) rows(w *Window) screenRows {
	if w.inPrompt {
		a.fitPrompt(w)
		return screenRows{text: a.promptRows(w, a.textWidth(w))}
	}
	return w.displayLines(a.textWidth(w), a.th, a.spin)
}

func (a *Editor) moveTo(w *Window, i int) {
	n := a.lineCount(w)
	// k above the prompt goes back to the transcript; j below the
	// transcript goes into the prompt, as the prompt ends the buffer.
	if w.inPrompt {
		// A selection in the prompt stays in it.
		if i < 0 && a.mode == modeVisual {
			i = 0
		}
		if i < 0 {
			a.leavePrompt(w)
			a.moveTo(w, a.lineCount(w)+i)
			return
		}
		w.Cur = min(i, n-1)
		a.clampCol(w)
		return
	}
	if i >= n && n > 0 && w.Buf.Prompt() != nil && a.mode == modeNormal {
		w.Cur = n - 1
		a.enterPrompt(w)
		a.moveTo(w, i-n)
		return
	}
	w.Cur = max(min(i, n-1), 0)
	if w.Buf.Edit() != nil {
		w.Cur = max(w.Cur, buffers.MetaRows)
	}
	w.Follow = w.Cur >= n-1
	a.clampCol(w)
}

func (a *Editor) move(w *Window, d int) { a.moveTo(w, w.Cur+d) }

// center puts the cursor line in the middle of the window, as zz does.
func center(w *Window) { w.Top = max(w.Cur-w.textH/2, 0) }

// goLine goes to line n: of the text in a file, which has other rows around
// it, and of the screen elsewhere.
func (a *Editor) goLine(w *Window, n int) {
	e := w.Buf.Edit()
	if e == nil {
		a.moveTo(w, n-1)
		return
	}
	line := e.Move("G", n).Line
	a.goTo(w, buffers.Pos{Line: line, Off: buffers.FirstNonBlank(e.Src[line])})
}

func (a *Editor) goEnd(w *Window, n int) {
	if n > 0 {
		a.leavePrompt(w)
		a.goLine(w, n)
		return
	}
	// The last line of a chat is the prompt's.
	if w.Buf.Prompt() != nil && a.mode == modeNormal {
		a.enterPrompt(w)
	}
	a.moveTo(w, a.lineCount(w)-1)
	w.Follow = true
}

func (a *Editor) clampCol(w *Window) {
	l := a.line(w)
	lw := l.PrefixWidth() + styled.Width(l.Text())
	w.Col = max(min(w.Col, lw-1), 0)
	// The cursor sits on the first column of a wide character.
	rs := []rune(strings.Repeat(" ", l.PrefixWidth()) + l.Text())
	w.Col = styled.Width(string(rs[:styled.RuneAt(rs, w.Col)]))
	// In a file and in the prompt the margin is not text.
	if w.Buf.Edit() != nil || w.inPrompt {
		w.Col = max(w.Col, l.PrefixWidth())
	}
}

// mark is m{a-z}, '{a-z} and `{a-z}: set a mark in the buffer, go to its
// line, or to its place. ” and “ go back to where the last jump started.
func (a *Editor) mark(m string, r rune) {
	w := a.cur
	b := w.Buf
	if b.Marks == nil {
		b.Marks = map[rune][2]int{}
	}
	// A Markdown file's rows move as its lines show raw or rendered, so its
	// marks are places in the source.
	if e := b.Edit(); e != nil {
		a.fromWindow(w)
		p, ok := b.Marks[r]
		switch {
		case m == "m" && r >= 'a' && r <= 'z':
			b.Marks[r] = [2]int{e.Line, e.Off}
		case m == "m":
		case r != '`' && r != '\'' && !ok:
			a.host.Notify("mark not set", a.th.Fg3)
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
			a.toWindow(w)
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
		a.host.Notify("mark not set", a.th.Fg3)
		return
	}
	b.Marks['\''] = [2]int{w.Cur, w.Col}
	a.moveTo(w, p[0])
	w.Follow = false
	if m == "`" {
		w.Col = p[1]
	} else {
		w.Col = a.line(w).PrefixWidth()
	}
	a.clampCol(w)
}

func (a *Editor) nextMsg(w *Window, d int) {
	lines := w.Buf.Lines(a.textWidth(w), a.th, a.spin)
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
	a.moveTo(w, i)
}

// railWidth is the left gutter of a Markdown window, where the outline rail
// goes. Narrow windows keep their columns for the text.
func railWidth(w *Window) int {
	if w.Buf.Edit() == nil || w.Buf.Edit().Plain() || w.Buf.Edit().InDiff() || w.rect.W < 60 {
		return 0
	}
	return 5
}
