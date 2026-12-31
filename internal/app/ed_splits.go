package app

import (
	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// --- windows ---

func (a *Editor) cycleWindow(d int) {
	wins := a.root.windows()
	for i, w := range wins {
		if w == a.cur {
			a.cur = wins[(i+d+len(wins))%len(wins)]
			return
		}
	}
}

func (a *Editor) focusDir(dir rune) {
	if w := neighbor(a.root.windows(), a.cur, dir); w != nil {
		a.cur = w
	}
}

func (a *Editor) splitCur(vert bool, b *buffers.Buffer) {
	if b == nil {
		b = a.cur.Buf
	}
	nw := newWindow(b)
	a.root.splitWindow(a.cur, nw, vert)
	a.equalAlways(vert)
	a.cur = nw
	if b.Edit() != nil {
		nw.Follow = false
		a.toWindow(nw)
	}
}

func (a *Editor) only() {
	a.cur.rect = styled.Rect{}
	a.root = leaf(a.cur, 1)
}

func (a *Editor) alternate() {
	if a.cur.Alt != nil {
		a.showBuf(a.cur, a.cur.Alt)
	}
}

// jumpBack is <C-o>: the window goes back to the buffer it showed before.
func (a *Editor) jumpBack() {
	w := a.cur
	if !w.back() {
		return
	}
	if w.Buf.Edit() != nil {
		a.toWindow(w)
	}
}

// showBuf shows a buffer in a window. A file's cursor is its place in
// the source, so the window takes it from there.
func (a *Editor) showBuf(w *Window, b *buffers.Buffer) {
	w.show(b)
	if b.Edit() != nil {
		a.toWindow(w)
	}
}

// equalAlways is Neovim's equalalways: after a split or a close, the windows
// get the same width (vert) or height.
func (a *Editor) equalAlways(vert bool) {
	if a.host.EqualAlways() {
		a.root.equalize(vert)
	}
}
