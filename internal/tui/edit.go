package tui

import (
	"math"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

var noPos = pos{-1, 0}

// promptText is an editor on a prompt's text, the cursor at its end. All of
// it shows as source.
func promptText(text string) *Editor {
	e := newEditor("", text)
	e.shown, e.shownTo = 0, math.MaxInt
	e.toEnd()
	return e
}

func (e *Editor) toEnd() { e.Line = len(e.Src) - 1; e.Off = len(e.Src[e.Line]) }

func (e *Editor) empty() bool { return len(e.Src) == 1 && len(e.Src[0]) == 0 }

// posAt is the source position under a row and column of lines.
func (e *Editor) posAt(lines []styled.Line, row, col int) pos {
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
	return pos{l.Src - 1, from + styled.RuneAt(drawn(src[from:end]), col-l.PrefixWidth())}
}

// drawn is the runes of a raw row as it shows: a tab is a space.
func drawn(rs []rune) []rune {
	return []rune(strings.ReplaceAll(string(rs), "\t", " "))
}

// rowCol is where a source position shows in lines.
func (e *Editor) rowCol(lines []styled.Line, p pos) (int, int) {
	for i, l := range lines {
		if l.Src != p.line+1 || l.Off > p.off {
			continue
		}
		if i+1 < len(lines) && lines[i+1].Src == l.Src && lines[i+1].Off > l.Off && lines[i+1].Off <= p.off {
			continue
		}
		col := l.PrefixWidth()
		if e.isRaw(p.line) {
			col += styled.Width(string(drawn(e.Src[p.line][l.Off:p.off])))
		}
		return i, col
	}
	return metaRows, 0
}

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

// editing is the text the cursor of w is in: a file's or a prompt's,
// nil in a transcript.
func (a *App) editing(w *Window) *Editor {
	e := w.Buf.Edit()
	if e == nil && w.inPrompt {
		e = w.Buf.Prompt().Editor
	}
	if e != nil {
		e.reg = &a.reg
	}
	return e
}

func (a *App) posAt(w *Window, row, col int) pos { return a.editing(w).posAt(a.rows(w), row, col) }

// fromWindow moves the text's cursor to the window's.
func (a *App) fromWindow(w *Window) {
	e, p := a.editing(w), a.posAt(w, w.Cur, w.Col)
	e.Line, e.Off = p.line, p.off
}

// toWindow moves the window's cursor to the text's.
func (a *App) toWindow(w *Window) {
	e := a.editing(w)
	e.Line = max(min(e.Line, len(e.Src)-1), 0)
	e.Off = max(min(e.Off, len(e.Src[e.Line])), 0)
	w.Cur, w.Col = e.rowCol(a.rows(w), e.cursor())
	if w.inPrompt {
		a.clampCol(w)
	} else {
		w.Follow = false
	}
}

// enterPrompt puts the Normal cursor of a chat in its prompt.
func (a *App) enterPrompt(w *Window) {
	if w.Buf.Prompt() == nil || w.inPrompt || w.Buf.Edit() != nil {
		return
	}
	w.chatCur, w.chatCol = w.Cur, w.Col
	w.inPrompt = true
	w.promptW = a.textWidth(w)
	a.toWindow(w)
}

func (a *App) leavePrompt(w *Window) {
	if w.inPrompt {
		a.fromWindow(w)
		w.outOfPrompt()
	}
}

// fitPrompt keeps the cursor on its rune when the prompt's width changes.
func (a *App) fitPrompt(w *Window) {
	tw := a.textWidth(w)
	if w.inPrompt && w.promptW > 0 && w.promptW != tw {
		e := w.Buf.Prompt().Editor
		w.Cur, w.Col = e.rowCol(a.promptRows(w, tw), e.posAt(a.promptRows(w, w.promptW), w.Cur, w.Col))
	}
	w.promptW = tw
}

// insert starts Insert in a file or a prompt.
func (a *App) insert(k rune) {
	w := a.cur
	if w.Buf.Edit() == nil {
		if w.Buf.Prompt() == nil {
			a.notify("this buffer is read-only; i writes in a session", a.th.Fg3)
			return
		}
		if v := a.sessions[w.Buf.Session]; v.State == protocol.StateResolved {
			a.notify(v.Name+" is resolved · :reopen to write to it", a.th.Fg3)
			return
		}
		defer a.fetchCompletions(w.Buf, "")
	}
	e := a.editing(w)
	if e == nil {
		if p := w.Buf.Prompt(); p != nil {
			p.save()
			a.toInsert(w)
		}
		return
	}
	a.fromWindow(w)
	e.save()
	switch k {
	case 'a':
		e.Off = min(e.Off+1, len(e.Src[e.Line]))
	case 'I':
		e.Off = firstNonBlank(e.Src[e.Line])
	case 'A', 'o':
		e.Off = len(e.Src[e.Line])
	case 'O':
		e.Off = 0
	}
	if k == 'o' || k == 'O' {
		at := e.Line
		e.insertText("\n")
		if k == 'O' {
			e.Line, e.Off = at, 0
		}
	}
	a.toInsert(w)
}

// toInsert starts Insert at the text's cursor.
func (a *App) toInsert(w *Window) {
	a.mode = modeInsert
	w.vmode = 0
	if e := w.Buf.Edit(); e != nil {
		e.shown, e.shownTo = e.Line, e.Line
		a.toWindow(w)
		return
	}
	w.Follow = true
}

// change runs f on the text w's cursor is in, and goes on in Insert when f
// says so.
func (a *App) change(w *Window, f func(e *Editor) (insert, ok bool)) {
	e := a.editing(w)
	a.fromWindow(w)
	insert, ok := f(e)
	if !ok {
		return
	}
	if insert {
		a.toInsert(w)
		return
	}
	if len(e.Src[e.Line]) > 0 {
		e.Off = min(e.Off, len(e.Src[e.Line])-1)
	}
	a.toWindow(w)
}

func (a *App) editNormal(k string, n int) {
	w := a.cur
	p := w.Buf.Prompt()
	switch {
	case k == "u" && p != nil && p.empty() && a.takeBack(w):
	case a.editing(w) != nil:
		a.change(w, func(e *Editor) (bool, bool) { return a.editOp(e, k, n) })
	case k == "x" && p != nil:
		a.stopTurn(w.Buf.Session)
	case k[0] == 'y':
		a.editOp(a.rowText(w), k, n)
	case (k == "p" || k == "P") && p != nil && a.reg.text != "":
		p.save()
		p.insertText(a.reg.text)
		w.Follow = true
	}
}

func (a *App) replace(c rune, n int) {
	a.change(a.cur, func(e *Editor) (bool, bool) { return false, e.replaceRunes(c, n) })
}

func (a *App) editVisual(k string) {
	w := a.cur
	p1, p2, vmode := a.posAt(w, w.vLine, w.vCol), a.posAt(w, w.Cur, w.Col), w.vmode
	w.vmode = 0
	a.mode = modeNormal
	a.change(w, func(e *Editor) (bool, bool) { return a.visualOp(e, p1, p2, vmode, k), true })
}

func (a *App) insertKey(k string, ev *tcell.EventKey) {
	w, p := a.cur, a.cur.Buf.Prompt()
	e, chat := w.Buf.Edit(), p != nil
	switch {
	case e == nil && !chat:
		a.mode = modeNormal
		return
	case e == nil:
		e = p.Editor
	}
	if a.ctrlR {
		a.ctrlR = false
		if strings.Contains(`"0+*`, k) {
			e.insertText(a.reg.text)
		}
		if !chat {
			a.toWindow(w)
		}
		return
	}
	if k == "<C-r>" {
		a.ctrlR = true
		return
	}
	if chat {
		if a.menuKey(k) {
			return
		}
		defer a.updateMenu()
		if long := promptKeys[k]; long != "" {
			k = long
		}
	}
	line, want := e.Src[e.Line], -1
	start := pos{e.Line, 0}
	switch k {
	case "<Esc>":
		e.dropEmptySave()
		a.endBlock(e)
		a.mode = modeNormal
		e.Off = max(e.Off-1, 0)
		if chat {
			w.outOfPrompt()
			a.enterPrompt(w)
			return
		}
	case "<CR>", "<S-CR>", "<C-j>", "<M-\r>":
		switch {
		case a.pasting || chat && k != "<CR>":
			e.insertText("\n")
		case chat:
			a.send()
			return
		default:
			e.newLine()
		}
	case "<BS>":
		e.remove(e.back(), e.cursor())
	case "<Del>":
		e.remove(e.cursor(), e.next())
	case "<Left>", "<Right>":
		to := e.back()
		if k == "<Right>" {
			to = e.next()
		}
		if chat || to.line == e.Line {
			e.Line, e.Off = to.line, to.off
		}
	case "<Up>", "<Down>":
		if chat {
			break
		}
		want = max(e.want, e.Off)
		e.Line = min(e.Line+1, len(e.Src)-1)
		if k == "<Up>" {
			e.Line = max(start.line-1, 0)
		}
		e.Off = min(want, len(e.Src[e.Line]))
	case "<Home>":
		if chat {
			e.Line = 0
		}
		e.Off = 0
	case "<End>":
		if chat {
			e.Line = len(e.Src) - 1
		}
		e.Off = len(e.Src[e.Line])
	case "<C-u>", "<C-w>":
		if e.Off == 0 && chat {
			if start = e.back(); k == "<C-w>" {
				start.off = wordStart(e.Src[start.line], start.off)
			}
		} else if k == "<C-w>" {
			start.off = wordStart(line, e.Off)
		}
		e.remove(start, e.cursor())
	case "<Tab>":
		tab := "  "
		if chat {
			tab = "\t"
		}
		e.insertText(tab)
	default:
		if ev.Key() == tcell.KeyRune {
			e.insertText(string(ev.Rune()))
		}
	}
	e.want = want
	if !chat && !a.pasting {
		a.toWindow(w)
	}
}
