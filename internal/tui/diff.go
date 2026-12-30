package tui

import (
	"slices"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

func (a *App) showDiff(w *Window, title, text string) {
	e := w.Buf.Edit()
	tw := newWindow(buffers.New(title, buffers.KindDiff, e.StartDiff(text)))
	tw.Follow = false
	a.diffWins[e] = tw
	a.root.splitWindow(w, tw, true)
	a.equalAlways(true)
	a.cur = w
	a.toWindow(w)
}

// closeDiff ends diff mode: the newer version's window closes.
func (a *App) closeDiff(e *buffers.Editor) {
	if !e.InDiff() {
		return
	}
	tw := a.diffWins[e]
	delete(a.diffWins, e)
	e.EndDiff()
	to, vert := a.root.closeWindow(tw)
	if to != nil {
		a.equalAlways(vert)
		if a.cur == tw {
			a.cur = to
		}
	}
	for _, w := range a.root.windows() {
		if w.Buf.Edit() == e {
			a.toWindow(w)
		}
	}
}

// diffOf is the source in diff mode that a window shows, its own or the one
// beside it.
func diffOf(w *Window) *buffers.Editor {
	if e := w.Buf.Edit(); e != nil && e.InDiff() {
		return e
	}
	if s, ok := w.Buf.Content.(*buffers.DiffSide); ok && s.Of.InDiff() {
		return s.Of
	}
	return nil
}

// diffJump is ]c and [c: the next or previous change.
func (a *App) diffJump(d int) {
	w := a.cur
	if w.Buf.Kind == buffers.KindReview {
		a.reviewMove(d)
		return
	}
	e := diffOf(w)
	if e == nil && w.Buf.Kind != buffers.KindTool && w.Buf.Kind != buffers.KindGit {
		a.notify("not in a diff", a.th.Fg3)
		return
	}
	a.lineCount(w)
	starts := w.Buf.Changes()
	if e != nil {
		starts = e.ChangeRows()
	}
	if d < 0 {
		starts = slices.Clone(starts)
		slices.Reverse(starts)
	}
	for _, row := range starts {
		if d > 0 && row > w.Cur || d < 0 && row < w.Cur {
			w.Cur, w.Follow = row, false
			if w.Buf.Edit() != nil {
				a.fromWindow(w)
			}
			center(w)
			return
		}
	}
}

// diffTake is do in the source and dp in the newer version: the change at
// the cursor comes from the newer version into the source.
func (a *App) diffTake() {
	w := a.cur
	e := diffOf(w)
	if e == nil {
		a.notify("not in a diff", a.th.Fg3)
		return
	}
	l := a.line(w)
	if !e.TakeChange(l.Src-1, l.Off < 0) {
		a.notify("no change here", a.th.Fg3)
		return
	}
	for _, ow := range a.root.windows() {
		if ow.Buf.Edit() == e {
			a.toWindow(ow)
		}
	}
}

// bindDiff keeps the window beside a diff on the same rows as the focused
// one, as Neovim's scrollbind and cursorbind do, and both sides at the
// narrower width.
// It returns the windows that follow.
func (a *App) bindDiff() []*Window {
	var out []*Window
	for _, w := range a.root.windows() {
		e := w.Buf.Edit()
		if e == nil || !e.InDiff() || a.root.find(a.diffWins[e]) == nil {
			continue
		}
		tw := a.diffWins[e]
		e.DiffWidth(min(a.textWidth(w), a.textWidth(tw)))
		lead, follow := w, tw
		if a.cur == tw {
			lead, follow = tw, w
		}
		follow.Top, follow.Cur = lead.Top, lead.Cur
		out = append(out, follow)
	}
	return out
}
