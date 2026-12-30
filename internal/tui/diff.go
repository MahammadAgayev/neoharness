package tui

import (
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/linediff"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// diffMode shows a file that changed on disk beside its unsaved edits.
// The disk copy on the right is read-only.
type diffMode struct {
	theirs []string
	// side is what the window beside the source shows.
	side *DiffSide
	// w is the text width of both sides: the narrower window's.
	w     int
	hunks []hunk
	// starts are the rows where each hunk begins.
	starts []int
}

// DiffSide is the disk copy of a file beside its unsaved edits, read-only. Its
// rows are drawn with the source's, so the two stay side by side.
type DiffSide struct {
	Scratch
	of *Editor
}

// hunk is a change between the source, lines mFrom..mTo, and the newer
// version, lines tFrom..tTo.
type hunk struct{ mFrom, mTo, tFrom, tTo int }

// renderDiff lays both sides out at avail cells: a pair of lines takes as
// many rows as the longer of the two, the shorter padded with filler rows,
// so the rows of the two windows stay side by side. The newer version's
// rows go to its buffer. A filler row has Off -1 and the Src of the source
// line above it, 0 on top.
func (e *Editor) renderDiff(avail int, th *styled.Theme, margin []styled.Span) []styled.Line {
	d := e.diff
	mine := make([]string, len(e.Src))
	for i, l := range e.Src {
		mine[i] = string(l)
	}
	ops := linediff.Lines(mine, d.theirs)
	d.hunks, d.starts = nil, nil
	fill := styled.Span{Text: strings.Repeat("╱", avail), Style: th.Separator}
	out := []styled.Line{{}, {Prefix: margin, Spans: []styled.Span{{Text: e.meta(), Style: th.Fg3}}}, {}}
	label := "on disk · read-only"
	theirs := []styled.Line{{}, {Prefix: margin, Spans: []styled.Span{{Text: label, Style: th.Fg3}}}, {}}
	rows := func(s string, src, at int, st styled.Span) []styled.Line {
		var ls []styled.Line
		r := []rune(strings.ReplaceAll(s, "\t", " "))
		starts := wrapRunes(r, avail)
		for j, from := range starts {
			end := len(r)
			if j+1 < len(starts) {
				end = starts[j+1]
			}
			l := styled.Line{Prefix: margin, Src: src, Off: at + from}
			if end > from {
				l.Spans = []styled.Span{{Text: string(r[from:end]), Style: st.Style}}
			}
			ls = append(ls, l)
		}
		return ls
	}
	last := -1
	pair := func(mi, ti int, changed bool) {
		mst, tst := styled.Span{Style: th.Fg}, styled.Span{Style: th.Fg2}
		if changed {
			mst, tst = styled.Span{Style: th.Wait}, styled.Span{Style: th.Run}
		}
		var m, t []styled.Line
		if mi >= 0 {
			m = rows(mine[mi], mi+1, 0, mst)
			last = mi
		}
		if ti >= 0 {
			t = rows(d.theirs[ti], 0, 0, tst)
		}
		for len(m) < max(len(t), 1) {
			m = append(m, styled.Line{Prefix: margin, Src: last + 1, Off: -1, Spans: []styled.Span{fill}})
		}
		for len(t) < len(m) {
			t = append(t, styled.Line{Prefix: margin, Spans: []styled.Span{fill}})
		}
		for k := range t {
			t[k].Src, t[k].Off = m[k].Src, m[k].Off
		}
		out, theirs = append(out, m...), append(theirs, t...)
	}
	i, j := 0, 0
	for k := 0; k < len(ops); {
		if ops[k].Kind == ' ' {
			pair(i, j, false)
			i, j, k = i+1, j+1, k+1
			continue
		}
		h := hunk{mFrom: i, tFrom: j}
		for ; k < len(ops) && ops[k].Kind != ' '; k++ {
			if ops[k].Kind == '-' {
				i++
			} else {
				j++
			}
		}
		h.mTo, h.tTo = i, j
		d.hunks, d.starts = append(d.hunks, h), append(d.starts, len(out))
		for n := 0; n < max(h.mTo-h.mFrom, h.tTo-h.tFrom); n++ {
			mi, ti := -1, -1
			if h.mFrom+n < h.mTo {
				mi = h.mFrom + n
			}
			if h.tFrom+n < h.tTo {
				ti = h.tFrom + n
			}
			pair(mi, ti, true)
		}
	}
	d.side.lines = theirs
	return out
}

func (a *App) showDiff(w *Window, title, text string) {
	e := w.Buf.Edit()
	side := &DiffSide{of: e}
	tw := newWindow(newBuffer(title, KindDiff, side))
	tw.Follow = false
	e.diff = &diffMode{theirs: strings.Split(text, "\n"), side: side}
	a.diffWins[e] = tw
	e.cacheW = 0
	a.root.splitWindow(w, tw, true)
	a.equalAlways(true)
	a.cur = w
	a.toWindow(w)
}

// closeDiff ends diff mode: the newer version's window closes.
func (a *App) closeDiff(e *Editor) {
	if e.diff == nil {
		return
	}
	tw := a.diffWins[e]
	delete(a.diffWins, e)
	e.diff = nil
	e.cacheW = 0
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
func diffOf(w *Window) *Editor {
	if e := w.Buf.Edit(); e != nil && e.diff != nil {
		return e
	}
	if s, ok := w.Buf.Content.(*DiffSide); ok && s.of.diff != nil {
		return s.of
	}
	return nil
}

// diffJump is ]c and [c: the next or previous change.
func (a *App) diffJump(d int) {
	w := a.cur
	if w.Buf.Kind == KindReview {
		a.reviewMove(d)
		return
	}
	e := diffOf(w)
	if e == nil && w.Buf.Kind != KindTool && w.Buf.Kind != KindGit {
		a.notify("not in a diff", a.th.Fg3)
		return
	}
	a.lineCount(w)
	starts := w.Buf.Changes()
	if e != nil {
		starts = e.changeRows()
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
	line, filler := l.Src-1, l.Off < 0
	at := -1
	for i, h := range e.diff.hunks {
		if h.mFrom == h.mTo && filler && line+1 == h.mFrom || line >= h.mFrom && line < h.mTo {
			at = i
			break
		}
	}
	if at < 0 {
		a.notify("no change here", a.th.Fg3)
		return
	}
	h := e.diff.hunks[at]
	e.save()
	var lines [][]rune
	for _, s := range e.diff.theirs[h.tFrom:h.tTo] {
		lines = append(lines, []rune(s))
	}
	e.Src = slices.Concat(e.Src[:h.mFrom], lines, e.Src[h.mTo:])
	if len(e.Src) == 0 {
		e.Src = [][]rune{{}}
	}
	e.changed()
	e.Line, e.Off = min(h.mFrom, len(e.Src)-1), 0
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
		if e == nil || e.diff == nil || a.root.find(a.diffWins[e]) == nil {
			continue
		}
		tw := a.diffWins[e]
		if tw := min(a.textWidth(w), a.textWidth(tw)); tw != e.diff.w {
			e.diff.w, e.cacheW = tw, 0
		}
		lead, follow := w, tw
		if a.cur == tw {
			lead, follow = tw, w
		}
		follow.Top, follow.Cur = lead.Top, lead.Cur
		out = append(out, follow)
	}
	return out
}
