package editor

import (
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

var NoPos = buffers.Pos{Line: -1, Off: 0}

var promptKeys = map[string]string{"<C-b>": "<Left>", "<C-f>": "<Right>", "<C-a>": "<Home>", "<C-e>": "<End>"}

// editing is the text the cursor of w is in: a file's or a prompt's,
// nil in a transcript.
func (ed *Editor) editing(w *Window) *buffers.Editor {
	e := w.Buf.Edit()
	if e == nil && w.InPrompt {
		e = w.Buf.Prompt().Editor
	}
	if e != nil {
		e.Reg = &ed.Reg
	}
	return e
}

func (ed *Editor) PosAt(w *Window, row, col int) buffers.Pos {
	return ed.editing(w).PosAt(ed.Rows(w).Text, row, col)
}

// FromWindow moves the text's cursor to the window's.
func (ed *Editor) FromWindow(w *Window) {
	e, p := ed.editing(w), ed.PosAt(w, w.Cur, w.Col)
	e.Line, e.Off = p.Line, p.Off
}

// ToWindow moves the window's cursor to the text's.
func (ed *Editor) ToWindow(w *Window) {
	e := ed.editing(w)
	e.Line = max(min(e.Line, len(e.Src)-1), 0)
	e.Off = max(min(e.Off, len(e.Src[e.Line])), 0)
	w.Cur, w.Col = e.RowCol(ed.Rows(w).Text, e.Cursor())
	if w.InPrompt {
		ed.ClampCol(w)
	} else {
		w.Follow = false
	}
}

// EnterPrompt puts the Normal cursor of a chat in its prompt.
func (ed *Editor) EnterPrompt(w *Window) {
	if w.Buf.Prompt() == nil || w.InPrompt || w.Buf.Edit() != nil {
		return
	}
	w.ChatCur, w.chatCol = w.Cur, w.Col
	w.InPrompt = true
	w.promptW = ed.TextWidth(w)
	ed.ToWindow(w)
}

func (ed *Editor) LeavePrompt(w *Window) {
	if w.InPrompt {
		ed.FromWindow(w)
		w.outOfPrompt()
	}
}

// FitPrompt keeps the cursor on its rune when the prompt's width changes.
func (ed *Editor) FitPrompt(w *Window) {
	tw := ed.TextWidth(w)
	if w.InPrompt && w.promptW > 0 && w.promptW != tw {
		e := w.Buf.Prompt().Editor
		w.Cur, w.Col = e.RowCol(ed.PromptRows(w, tw), e.PosAt(ed.PromptRows(w, w.promptW), w.Cur, w.Col))
	}
	w.promptW = tw
}

// Insert starts Insert in a file or a prompt.
func (ed *Editor) Insert(k rune) {
	w := ed.Cur
	if w.Buf.Edit() == nil {
		if w.Buf.Prompt() == nil {
			ed.host.Notify("this buffer is read-only; i writes in a session", ed.Th.Fg3)
			return
		}
		if !ed.host.MayWrite(w.Buf) {
			return
		}
	}
	e := ed.editing(w)
	if e == nil {
		if p := w.Buf.Prompt(); p != nil {
			p.SaveUndo()
			ed.ToInsert(w)
		}
		return
	}
	ed.FromWindow(w)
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
	ed.ToInsert(w)
}

// ToInsert starts Insert at the text's cursor.
func (ed *Editor) ToInsert(w *Window) {
	ed.Mode = ModeInsert
	w.Vmode = 0
	if e := w.Buf.Edit(); e != nil {
		e.Shown, e.ShownTo = e.Line, e.Line
		ed.ToWindow(w)
		return
	}
	w.Follow = true
}

// change runs f on the text w's cursor is in, and goes on in Insert when f
// says so.
func (ed *Editor) change(w *Window, f func(e *buffers.Editor) (insert, ok bool)) {
	e := ed.editing(w)
	ed.FromWindow(w)
	insert, ok := f(e)
	if !ok {
		return
	}
	if insert {
		ed.ToInsert(w)
		return
	}
	if len(e.Src[e.Line]) > 0 {
		e.Off = min(e.Off, len(e.Src[e.Line])-1)
	}
	ed.ToWindow(w)
}

func (ed *Editor) editNormal(k string, n int) {
	w := ed.Cur
	p := w.Buf.Prompt()
	switch {
	case k == "u" && p != nil && p.Empty() && ed.host.TakeBack(w):
	case ed.editing(w) != nil:
		ed.change(w, func(e *buffers.Editor) (bool, bool) { return ed.editOp(e, k, n) })
	case k == "x" && p != nil:
		ed.host.StopTurn(w.Buf.Session)
	case k[0] == 'y':
		ed.editOp(ed.rowText(w), k, n)
	case (k == "p" || k == "P") && p != nil && ed.Reg.Text != "":
		p.SaveUndo()
		p.InsertText(ed.Reg.Text)
		w.Follow = true
	}
}

func (ed *Editor) replace(c rune, n int) {
	ed.change(ed.Cur, func(e *buffers.Editor) (bool, bool) { return false, e.ReplaceRunes(c, n) })
}

func (ed *Editor) editVisual(k string) {
	w := ed.Cur
	p1, p2, vmode := ed.PosAt(w, w.VLine, w.VCol), ed.PosAt(w, w.Cur, w.Col), w.Vmode
	w.Vmode = 0
	ed.Mode = ModeNormal
	ed.change(w, func(e *buffers.Editor) (bool, bool) { return ed.visualOp(e, p1, p2, vmode, k), true })
}

func (ed *Editor) InsertKey(k string, ev *tcell.EventKey) {
	w, p := ed.Cur, ed.Cur.Buf.Prompt()
	e, chat := w.Buf.Edit(), p != nil
	switch {
	case e == nil && !chat:
		ed.Mode = ModeNormal
		return
	case e == nil:
		e = p.Editor
	}
	if ed.ctrlR {
		ed.ctrlR = false
		if strings.Contains(`"0+*`, k) {
			e.InsertText(ed.Reg.Text)
		}
		if !chat {
			ed.ToWindow(w)
		}
		return
	}
	if k == "<C-r>" {
		ed.ctrlR = true
		return
	}
	if chat {
		if ed.host.MenuKey(k) {
			return
		}
		defer ed.host.Typed()
		if long := promptKeys[k]; long != "" {
			k = long
		}
	}
	line, want := e.Src[e.Line], -1
	start := buffers.Pos{Line: e.Line, Off: 0}
	switch k {
	case "<Esc>":
		e.DropEmptySave()
		ed.endBlock(e)
		ed.Mode = ModeNormal
		e.Off = max(e.Off-1, 0)
		if chat {
			w.outOfPrompt()
			ed.EnterPrompt(w)
			return
		}
	case "<CR>", "<S-CR>", "<C-j>", "<M-\r>":
		switch {
		case ed.Pasting || chat && k != "<CR>":
			e.InsertText("\n")
		case chat:
			ed.host.Send()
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
	if !chat && !ed.Pasting {
		ed.ToWindow(w)
	}
}
