package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

func (a *Editor) escape() {
	if a.mode == modeVisual {
		a.cur.vmode = 0
		a.mode = modeNormal
	}
}

// --- visual and yank ---

// vBlock is the vmode of block Visual, the rune <C-v> types, as Vim names it.
const vBlock = '\x16'

func (a *Editor) visual(m rune) {
	w := a.cur
	if a.mode == modeVisual && w.vmode == m {
		w.vmode = 0
		a.mode = modeNormal
		return
	}
	if a.mode != modeVisual {
		w.vLine, w.vCol = w.Cur, w.Col
	}
	w.vmode = m
	a.mode = modeVisual
}

// clip copies to the system clipboard with OSC 52, which works inside tmux
// and over ssh where no local clipboard tool can. Some terminals ignore it,
// so a local macOS session uses pbcopy too.
func (a *Editor) clip(s string, n int) {
	if err := a.host.Copy(s); err != nil {
		a.host.Notify(err.Error(), a.th.Alert)
		return
	}
	if n == 1 {
		a.host.Notify("yanked 1 line", a.th.Fg2)
	} else {
		a.host.Notify(fmt.Sprintf("yanked %d lines", n), a.th.Fg2)
	}
}

type blockChange struct{ line, to, off int }

// blockOp runs d, x, c or y on the runes from off up to end of the lines
// from line to to. Short lines give what they have.
func (a *Editor) blockOp(e *buffers.Editor, line, to, off, end int, k string) bool {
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
func (a *Editor) endBlock(e *buffers.Editor) {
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
