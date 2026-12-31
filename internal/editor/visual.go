package editor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// Escape leaves Visual.
func (ed *Editor) Escape() {
	if ed.Mode == ModeVisual {
		ed.Cur.Vmode = 0
		ed.Mode = ModeNormal
	}
}

// --- visual and yank ---

// VBlock is the vmode of block Visual, the rune <C-v> types, as Vim names it.
const VBlock = '\x16'

func (ed *Editor) Visual(m rune) {
	w := ed.Cur
	if ed.Mode == ModeVisual && w.Vmode == m {
		w.Vmode = 0
		ed.Mode = ModeNormal
		return
	}
	if ed.Mode != ModeVisual {
		w.VLine, w.VCol = w.Cur, w.Col
	}
	w.Vmode = m
	ed.Mode = ModeVisual
}

// clip copies to the system clipboard with OSC 52, which works inside tmux
// and over ssh where no local clipboard tool can. Some terminals ignore it,
// so a local macOS session uses pbcopy too.
func (ed *Editor) clip(s string, n int) {
	if err := ed.host.Copy(s); err != nil {
		ed.host.Notify(err.Error(), ed.Th.Alert)
		return
	}
	if n == 1 {
		ed.host.Notify("yanked 1 line", ed.Th.Fg2)
	} else {
		ed.host.Notify(fmt.Sprintf("yanked %d lines", n), ed.Th.Fg2)
	}
}

type blockChange struct{ line, to, off int }

// blockOp runs d, x, c or y on the runes from off up to end of the lines
// from line to to. Short lines give what they have.
func (ed *Editor) blockOp(e *buffers.Editor, line, to, off, end int, k string) bool {
	parts := make([]string, 0, to-line+1)
	for l := line; l <= to; l++ {
		src := e.Src[l]
		parts = append(parts, string(src[min(off, len(src)):min(end, len(src))]))
	}
	e.Reg.Text, e.Reg.Lines = strings.Join(parts, "\n"), false
	if k == "y" {
		e.Line, e.Off = line, min(off, len(e.Src[line]))
		ed.clip(e.Reg.Text, to-line+1)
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
		ed.block = &blockChange{line, to, off}
		return true
	}
	return false
}

// endBlock is <Esc> after c in block Visual: what Insert typed on the
// block's first line goes on its other lines too, at the same column.
func (ed *Editor) endBlock(e *buffers.Editor) {
	b := ed.block
	ed.block = nil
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
