package editor

import (
	"slices"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// ChromeRows are the rows on top of each pane, over its text: none, as in
// Vim. A pane's status line is its last row.
const ChromeRows = 0

// Window shows one buffer, with its own cursor and scroll.
type Window struct {
	Buf *buffers.Buffer
	Alt *buffers.Buffer
	// Top is the first visible line, Cur the cursor line, Col the cursor
	// column in cells (prefix included).
	Top, Cur, Col int
	// Follow keeps the cursor on the last line as lines are appended.
	Follow bool
	// Visual selection: Vmode is 0, 'v' or 'V'; the anchor is where it began.
	Vmode         rune
	VLine, VCol   int
	Rect          styled.Rect
	TextH, LinesN int
	// LinesW and LinesBuf are the text width and buffer the lines were
	// last drawn for, to keep the cursor on its text when the width changes.
	LinesW   int
	LinesBuf *buffers.Buffer
	// Dock is the rows above the prompt, a blank one first (rows.go).
	Dock []styled.Line
	// Folds are the plugin widgets open in this window, by session and ID.
	Folds map[string]bool
	// DockFrom is the first line of the prompt dock, and DockGap the rows
	// drawn between it and the stream above, to keep it on the prompt.
	DockFrom, DockGap int
	// jumps are the buffers the window showed before, the newest last, for
	// <C-o>; views are where the window was in each.
	jumps []*buffers.Buffer
	views map[*buffers.Buffer]view
	// InPrompt says the Normal cursor is in a chat's prompt (prompt.go).
	InPrompt         bool
	ChatCur, chatCol int
	// promptW is the width the prompt's Cur and Col are for.
	promptW int
	// PromptTop is the screen row of the first prompt row drawn, PromptFirst
	// which row of the prompt it is, and PromptRows how many show.
	PromptTop, PromptFirst, PromptRows int
	// ByMouse says the mouse put the cursor where it is. The view then stays
	// still until a key: a scroll would move the text from under the pointer.
	ByMouse bool
	// Seen is the buffer's grew when the window last showed its end.
	Seen map[*buffers.Buffer]int
}

// LineAt is the line on a row of the window's text; -1 for none.
func (w *Window) LineAt(row int) int {
	li := w.Top + row
	if li >= w.DockFrom {
		if li -= w.DockGap; li < w.DockFrom {
			return -1
		}
	}
	if row < 0 || row >= w.TextH || li >= w.LinesN {
		return -1
	}
	return li
}

// ToggleWidget opens or closes a session's widget in this window.
func (w *Window) ToggleWidget(session, id string) {
	if w.Folds == nil {
		w.Folds = map[string]bool{}
	}
	key := session + "/" + id
	w.Folds[key] = !w.Folds[key]
}

// outOfPrompt puts Cur and Col back on the transcript.
func (w *Window) outOfPrompt() {
	if w.InPrompt {
		w.Cur, w.Col, w.InPrompt = w.ChatCur, w.chatCol, false
	}
}

type view struct {
	top, cur, col int
	follow        bool
}

const maxJumps = 50

func NewWindow(b *buffers.Buffer) *Window { return &Window{Buf: b, Follow: true} }

// Show switches the window to another buffer, remembering the old one for
// <C-^> and <C-o>.
func (w *Window) Show(b *buffers.Buffer) {
	if b == w.Buf {
		return
	}
	w.jumps = append(slices.DeleteFunc(w.jumps, func(j *buffers.Buffer) bool { return j == w.Buf || j == b }), w.Buf)
	if len(w.jumps) > maxJumps {
		w.jumps = w.jumps[1:]
	}
	w.swap(b)
}

// back is <C-o>: the window shows the buffer it showed before.
func (w *Window) back() bool {
	if len(w.jumps) == 0 {
		return false
	}
	b := w.jumps[len(w.jumps)-1]
	w.jumps = w.jumps[:len(w.jumps)-1]
	w.swap(b)
	return true
}

// swap shows b where the window last was in it.
func (w *Window) swap(b *buffers.Buffer) {
	w.outOfPrompt()
	if w.views == nil {
		w.views = map[*buffers.Buffer]view{}
	}
	w.views[w.Buf] = view{w.Top, w.Cur, w.Col, w.Follow}
	w.Alt = w.Buf
	w.Buf = b
	w.Dock = nil
	w.Vmode = 0
	if v, ok := w.views[b]; ok {
		w.Top, w.Cur, w.Col, w.Follow = v.top, v.cur, v.col, v.follow
		return
	}
	w.Top, w.Cur, w.Col = 0, 0, 0
	// A chat follows its end; help and files read from the top.
	w.Follow = b.Kind != buffers.KindHelp && b.Kind != buffers.KindFile
}

// Forget drops a buffer that is gone from the window's history.
func (w *Window) Forget(b *buffers.Buffer) {
	if w.Alt == b {
		w.Alt = nil
	}
	w.jumps = slices.DeleteFunc(w.jumps, func(j *buffers.Buffer) bool { return j == b })
	delete(w.views, b)
}

// node is a split tree: a leaf holds a window; an inner node lays its kids
// out left to right (vert) or top to bottom.
type node struct {
	Vert   bool
	Kids   []*node
	Weight float64
	Win    *Window
	parent *node
}

func Leaf(w *Window, weight float64) *node { return &node{Win: w, Weight: weight} }

func Split(vert bool, kids ...*node) *node {
	n := &node{Vert: vert, Weight: 1}
	for _, k := range kids {
		k.parent = n
		n.Kids = append(n.Kids, k)
	}
	return n
}

// Layout assigns every window its area. sep is called for each separator
// column between side-by-side kids.
func (n *node) Layout(r styled.Rect, sep func(x, y, h int)) {
	if n.Win != nil {
		n.Win.Rect = r
		return
	}
	total := 0.0
	for _, k := range n.Kids {
		total += k.Weight
	}
	if n.Vert {
		// Each separator takes its column and a blank one after it, so every
		// pane's text starts as far from the line on its left.
		avail := r.W - 2*(len(n.Kids)-1)
		x := r.X
		for i, k := range n.Kids {
			w := int(float64(avail) * k.Weight / total)
			if i == len(n.Kids)-1 {
				w = r.X + r.W - x
			}
			k.Layout(styled.Rect{X: x, Y: r.Y, W: w, H: r.H}, sep)
			x += w
			if i < len(n.Kids)-1 {
				sep(x, r.Y, r.H)
				x += 2
			}
		}
		return
	}
	y := r.Y
	for i, k := range n.Kids {
		h := int(float64(r.H) * k.Weight / total)
		if i == len(n.Kids)-1 {
			h = r.Y + r.H - y
		}
		k.Layout(styled.Rect{X: r.X, Y: y, W: r.W, H: h}, sep)
		y += h
	}
}

func (n *node) Windows() []*Window {
	if n.Win != nil {
		return []*Window{n.Win}
	}
	var out []*Window
	for _, k := range n.Kids {
		out = append(out, k.Windows()...)
	}
	return out
}

func (n *node) Find(w *Window) *node {
	if n.Win == w {
		return n
	}
	for _, k := range n.Kids {
		if f := k.Find(w); f != nil {
			return f
		}
	}
	return nil
}

// SplitWindow puts nw right of w (vert) or above it, sharing w's space: the
// user's Neovim has splitright and nosplitbelow.
func (n *node) SplitWindow(w, nw *Window, vert bool) {
	l := n.Find(w)
	if l == nil {
		return
	}
	p := l.parent
	if p != nil && p.Vert == vert {
		l.Weight /= 2
		nl := Leaf(nw, l.Weight)
		nl.parent = p
		for i, k := range p.Kids {
			if k == l {
				if vert {
					i++
				}
				p.Kids = append(p.Kids[:i], append([]*node{nl}, p.Kids[i:]...)...)
				break
			}
		}
		return
	}
	// Turn the leaf into an inner node holding the old window and the new.
	old := Leaf(w, 1)
	nl := Leaf(nw, 1)
	l.Win = nil
	l.Vert = vert
	old.parent, nl.parent = l, l
	l.Kids = []*node{nl, old}
	if vert {
		l.Kids = []*node{old, nl}
	}
}

// CloseWindow removes w and gives its space to one neighbor, as Neovim does
// with splitright and nosplitbelow: the window on the left, or the one
// below. It returns the window that got the space, nil for the last window,
// and whether the space was a width.
func (n *node) CloseWindow(w *Window) (*Window, bool) {
	l := n.Find(w)
	if l == nil || l.parent == nil {
		return nil, false
	}
	p := l.parent
	vert := p.Vert
	var to *node
	for i, k := range p.Kids {
		if k == l {
			if i+1 < len(p.Kids) && (!p.Vert || i == 0) {
				to = p.Kids[i+1]
			} else {
				to = p.Kids[i-1]
			}
			p.Kids = append(p.Kids[:i], p.Kids[i+1:]...)
			break
		}
	}
	to.Weight += l.Weight
	if len(p.Kids) == 1 {
		// Collapse: the parent becomes its only kid.
		only := p.Kids[0]
		p.Win, p.Vert, p.Kids = only.Win, only.Vert, only.Kids
		for _, k := range p.Kids {
			k.parent = p
		}
		to = p
	}
	return to.Windows()[0], vert
}

// count is how many windows are side by side in n (vert) or one above the
// other.
func (n *node) count(vert bool) int {
	if n.Win != nil {
		return 1
	}
	c := 0
	for _, k := range n.Kids {
		if n.Vert == vert {
			c += k.count(vert)
		} else {
			c = max(c, k.count(vert))
		}
	}
	return c
}

// equalize gives every window the same width (vert) or height. As in
// Neovim, a kid's share is its count of windows, not one share per kid.
func (n *node) equalize(vert bool) {
	for _, k := range n.Kids {
		if n.Vert == vert {
			k.Weight = float64(k.count(vert))
		}
		k.equalize(vert)
	}
}

// neighbor finds the window next to w in a direction: 'h', 'j', 'k', 'l'.
func neighbor(wins []*Window, w *Window, dir rune) *Window {
	r := w.Rect
	// In the prompt, Cur is a prompt row and not a transcript row: the
	// cursor's row is then out of the window, and it stays in it.
	cx, cy := r.X+min(w.Col, r.W-1), r.Y+ChromeRows+max(min(w.Cur-w.Top, r.H-1-ChromeRows), 0)
	var best *Window
	bestD := 1 << 30
	for _, o := range wins {
		if o == w {
			continue
		}
		q := o.Rect
		var d int
		switch dir {
		case 'h':
			if q.X+q.W > r.X || cy < q.Y || cy >= q.Y+q.H {
				continue
			}
			d = r.X - (q.X + q.W)
		case 'l':
			if q.X < r.X+r.W || cy < q.Y || cy >= q.Y+q.H {
				continue
			}
			d = q.X - (r.X + r.W)
		case 'k':
			if q.Y+q.H > r.Y || cx < q.X || cx >= q.X+q.W {
				continue
			}
			d = r.Y - (q.Y + q.H)
		case 'j':
			if q.Y < r.Y+r.H || cx < q.X || cx >= q.X+q.W {
				continue
			}
			d = q.Y - (r.Y + r.H)
		}
		if d < bestD {
			best, bestD = o, d
		}
	}
	return best
}
