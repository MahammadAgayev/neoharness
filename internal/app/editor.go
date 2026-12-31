package app

import (
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// settle keeps a file window's cursor on its place in the source after
// a key. The rows change when another line turns raw; the Visual start moves
// with them. In Insert the editor's cursor is the true place, as the keys
// move it in the source.
func (a *App) settle(w *Window) {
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
func (a *App) shown(w *Window, p buffers.Pos) (from, to int, v buffers.Pos) {
	if w.vmode == 0 {
		return p.Line, p.Line, v
	}
	v = a.posAt(w, w.vLine, w.vCol)
	return min(p.Line, v.Line), max(p.Line, v.Line), v
}

// goTo moves the cursor to p, a place in the text. The rows of a file move as
// its lines show raw or rendered, so the selection's start moves with them.
func (a *App) goTo(w *Window, p buffers.Pos) {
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

// dropEdit reloads a file from disk and closes its conflict diff.
func (a *App) dropEdit() {
	if err := a.reloadFile(a.cur.Buf); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
}

func (a *App) saveEdit(force bool) bool {
	e := a.cur.Buf.Edit()
	if err := a.saveFile(e, force); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return false
	}
	return !e.InDiff()
}

// takeBack is u in a chat with an empty prompt, as Esc in Claude Code: the
// person's last message comes back to the prompt while the agent has not
// answered it. A queued one leaves the queue; one whose turn runs stops it
// and leaves the transcript. It reports whether there was such a message.
func (a *App) takeBack(w *Window) bool {
	b := w.Buf
	var text string
	var err error
	queued, waits := b.Chat().Queued()
	said, last := b.Chat().LastSaid()
	switch {
	case waits:
		text, err = queued.Text, a.srv.Unqueue(b.Workspace, b.Session, queued.At)
	case last && a.srv.sessions[b.Session].Allows(protocol.CanTakeBack):
		text, err = said, a.srv.TakeBack(b.Workspace, b.Session)
	default:
		return false
	}
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return true
	}
	b.Prompt().TakeBack(text)
	if w.inPrompt {
		a.leavePrompt(w)
	}
	a.enterPrompt(w)
	w.Follow = true
	return true
}

type blockChange struct{ line, to, off int }

// blockOp runs d, x, c or y on the runes from off up to end of the lines
// from line to to. Short lines give what they have.
func (a *App) blockOp(e *buffers.Editor, line, to, off, end int, k string) bool {
	parts := make([]string, 0, to-line+1)
	for l := line; l <= to; l++ {
		src := e.Src[l]
		parts = append(parts, string(src[min(off, len(src)):min(end, len(src))]))
	}
	e.Reg.Text, e.Reg.Lines = strings.Join(parts, "\n"), false
	if k == "y" {
		e.Line, e.Off = line, min(off, len(e.Src[line]))
		a.clip(e.Reg.Text, to-line+1)
		return false
	}
	e.SaveUndo()
	for l := line; l <= to; l++ {
		src := e.Src[l]
		e.Src[l] = slices.Delete(slices.Clone(src), min(off, len(src)), min(end, len(src)))
	}
	e.Edited()
	e.Line, e.Off = line, min(off, len(e.Src[line]))
	if k == "c" {
		a.block = &blockChange{line, to, off}
		return true
	}
	return false
}

// endBlock is <Esc> after c in block Visual: what Insert typed on the
// block's first line goes on its other lines too, at the same column.
func (a *App) endBlock(e *buffers.Editor) {
	b := a.block
	a.block = nil
	if b == nil || e.Line != b.line || e.Off < b.off || b.to >= len(e.Src) {
		return
	}
	typed := e.Src[b.line][b.off:e.Off]
	for l := b.line + 1; l <= b.to; l++ {
		if len(e.Src[l]) >= b.off {
			e.Src[l] = slices.Insert(slices.Clone(e.Src[l]), b.off, typed...)
		}
	}
	e.Edited()
}
