package app

import (
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

var noPos = buffers.Pos{Line: -1, Off: 0}

var promptKeys = map[string]string{"<C-b>": "<Left>", "<C-f>": "<Right>", "<C-a>": "<Home>", "<C-e>": "<End>"}

// editing is the text the cursor of w is in: a file's or a prompt's,
// nil in a transcript.
func (a *App) editing(w *Window) *buffers.Editor {
	e := w.Buf.Edit()
	if e == nil && w.inPrompt {
		e = w.Buf.Prompt().Editor
	}
	if e != nil {
		e.Reg = &a.reg
	}
	return e
}

func (a *App) posAt(w *Window, row, col int) buffers.Pos {
	return a.editing(w).PosAt(a.rows(w).text, row, col)
}

// fromWindow moves the text's cursor to the window's.
func (a *App) fromWindow(w *Window) {
	e, p := a.editing(w), a.posAt(w, w.Cur, w.Col)
	e.Line, e.Off = p.Line, p.Off
}

// toWindow moves the window's cursor to the text's.
func (a *App) toWindow(w *Window) {
	e := a.editing(w)
	e.Line = max(min(e.Line, len(e.Src)-1), 0)
	e.Off = max(min(e.Off, len(e.Src[e.Line])), 0)
	w.Cur, w.Col = e.RowCol(a.rows(w).text, e.Cursor())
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
		w.Cur, w.Col = e.RowCol(a.promptRows(w, tw), e.PosAt(a.promptRows(w, w.promptW), w.Cur, w.Col))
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
		if v := a.srv.sessions[w.Buf.Session]; v.State == protocol.StateResolved {
			a.notify(v.Name+" is resolved · :reopen to write to it", a.th.Fg3)
			return
		}
		defer a.fetchCompletions(w.Buf, "")
	}
	e := a.editing(w)
	if e == nil {
		if p := w.Buf.Prompt(); p != nil {
			p.SaveUndo()
			a.toInsert(w)
		}
		return
	}
	a.fromWindow(w)
	e.SaveUndo()
	switch k {
	case 'a':
		e.Off = min(e.Off+1, len(e.Src[e.Line]))
	case 'I':
		e.Off = buffers.FirstNonBlank(e.Src[e.Line])
	case 'A', 'o':
		e.Off = len(e.Src[e.Line])
	case 'O':
		e.Off = 0
	}
	if k == 'o' || k == 'O' {
		at := e.Line
		e.InsertText("\n")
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
		e.Shown, e.ShownTo = e.Line, e.Line
		a.toWindow(w)
		return
	}
	w.Follow = true
}

// change runs f on the text w's cursor is in, and goes on in Insert when f
// says so.
func (a *App) change(w *Window, f func(e *buffers.Editor) (insert, ok bool)) {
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
	case k == "u" && p != nil && p.Empty() && a.takeBack(w):
	case a.editing(w) != nil:
		a.change(w, func(e *buffers.Editor) (bool, bool) { return a.editOp(e, k, n) })
	case k == "x" && p != nil:
		a.stopTurn(w.Buf.Session)
	case k[0] == 'y':
		a.editOp(a.rowText(w), k, n)
	case (k == "p" || k == "P") && p != nil && a.reg.Text != "":
		p.SaveUndo()
		p.InsertText(a.reg.Text)
		w.Follow = true
	}
}

func (a *App) replace(c rune, n int) {
	a.change(a.cur, func(e *buffers.Editor) (bool, bool) { return false, e.ReplaceRunes(c, n) })
}

func (a *App) editVisual(k string) {
	w := a.cur
	p1, p2, vmode := a.posAt(w, w.vLine, w.vCol), a.posAt(w, w.Cur, w.Col), w.vmode
	w.vmode = 0
	a.mode = modeNormal
	a.change(w, func(e *buffers.Editor) (bool, bool) { return a.visualOp(e, p1, p2, vmode, k), true })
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
			e.InsertText(a.reg.Text)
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
	start := buffers.Pos{Line: e.Line, Off: 0}
	switch k {
	case "<Esc>":
		e.DropEmptySave()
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
			e.InsertText("\n")
		case chat:
			a.send()
			return
		default:
			e.NewLine()
		}
	case "<BS>":
		e.Remove(e.Back(), e.Cursor())
	case "<Del>":
		e.Remove(e.Cursor(), e.Next())
	case "<Left>", "<Right>":
		to := e.Back()
		if k == "<Right>" {
			to = e.Next()
		}
		if chat || to.Line == e.Line {
			e.Line, e.Off = to.Line, to.Off
		}
	case "<Up>", "<Down>":
		if chat {
			break
		}
		want = max(e.Want, e.Off)
		e.Line = min(e.Line+1, len(e.Src)-1)
		if k == "<Up>" {
			e.Line = max(start.Line-1, 0)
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
			if start = e.Back(); k == "<C-w>" {
				start.Off = wordStart(e.Src[start.Line], start.Off)
			}
		} else if k == "<C-w>" {
			start.Off = wordStart(line, e.Off)
		}
		e.Remove(start, e.Cursor())
	case "<Tab>":
		tab := "  "
		if chat {
			tab = "\t"
		}
		e.InsertText(tab)
	default:
		if ev.Key() == tcell.KeyRune {
			e.InsertText(string(ev.Rune()))
		}
	}
	e.Want = want
	if !chat && !a.pasting {
		a.toWindow(w)
	}
}
