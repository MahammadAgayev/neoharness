package editor

import (
	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// --- windows ---

func (ed *Editor) cycleWindow(d int) {
	wins := ed.Root.Windows()
	for i, w := range wins {
		if w == ed.Cur {
			ed.Cur = wins[(i+d+len(wins))%len(wins)]
			return
		}
	}
}

func (ed *Editor) focusDir(dir rune) {
	if w := neighbor(ed.Root.Windows(), ed.Cur, dir); w != nil {
		ed.Cur = w
	}
}

func (ed *Editor) SplitCur(vert bool, b *buffers.Buffer) {
	if b == nil {
		b = ed.Cur.Buf
	}
	nw := NewWindow(b)
	ed.Root.SplitWindow(ed.Cur, nw, vert)
	ed.EqualAlways(vert)
	ed.Cur = nw
	if b.Edit() != nil {
		nw.Follow = false
		ed.ToWindow(nw)
	}
}

func (ed *Editor) Only() {
	ed.Cur.Rect = styled.Rect{}
	ed.Root = Leaf(ed.Cur, 1)
}

func (ed *Editor) alternate() {
	if ed.Cur.Alt != nil {
		ed.ShowBuf(ed.Cur, ed.Cur.Alt)
	}
}

// jumpBack is <C-o>: the window goes back to the buffer it showed before.
func (ed *Editor) jumpBack() {
	w := ed.Cur
	if !w.back() {
		return
	}
	if w.Buf.Edit() != nil {
		ed.ToWindow(w)
	}
}

// ShowBuf shows a buffer in a window. A file's cursor is its place in
// the source, so the window takes it from there.
func (ed *Editor) ShowBuf(w *Window, b *buffers.Buffer) {
	w.Show(b)
	if b.Edit() != nil {
		ed.ToWindow(w)
	}
}

// EqualAlways is Neovim's equalalways: after a split or a close, the windows
// get the same width (vert) or height.
func (ed *Editor) EqualAlways(vert bool) {
	if ed.host.EqualAlways() {
		ed.Root.equalize(vert)
	}
}
