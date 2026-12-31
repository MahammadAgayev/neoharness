package app

import "github.com/MahammadAgayev/neoharness/internal/buffers"

// settle keeps a file window's cursor on its place in the source after
// a key. The rows change when another line turns raw; the Visual start moves
// with them. In Insert the editor's cursor is the true place, as the keys
// move it in the source.
func (a *Editor) settle(w *Window) {
	e := w.Buf.Edit()
	if e == nil || e.InDiff() || a.pasting {
		return
	}
	p := e.Cursor()
	if a.mode != modeInsert {
		p = a.posAt(w, w.Cur, w.Col)
	}
	if from, to, _ := a.shown(w, p); from != e.Shown || to != e.ShownTo {
		a.goTo(w, p)
	}
}

// shown is the lines of a file that show raw with the cursor at p: its own,
// and in Visual those up to v, where the selection started.
func (a *Editor) shown(w *Window, p buffers.Pos) (from, to int, v buffers.Pos) {
	if w.vmode == 0 {
		return p.Line, p.Line, v
	}
	v = a.posAt(w, w.vLine, w.vCol)
	return min(p.Line, v.Line), max(p.Line, v.Line), v
}

// goTo moves the cursor to p, a place in the text. The rows of a file move as
// its lines show raw or rendered, so the selection's start moves with them.
func (a *Editor) goTo(w *Window, p buffers.Pos) {
	e := a.editing(w)
	from, to, v := a.shown(w, p)
	if !w.inPrompt {
		e.Shown, e.ShownTo = from, to
	}
	e.Line, e.Off = p.Line, p.Off
	a.toWindow(w)
	if w.vmode != 0 {
		w.vLine, w.vCol = e.RowCol(a.rows(w).text, v)
	}
}
