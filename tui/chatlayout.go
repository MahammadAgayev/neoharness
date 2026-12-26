package tui

// A chat may be shown in two splits of different widths. Each keeps the
// rows before the first changing block, and reuses the space for its tail.
type chatLayout struct {
	width, blocks, rows int
	lines               []Line
	stream              string
	streamRows          []Line
}

func (b *Buffer) chatLayout(w int) *chatLayout {
	if b.layouts[0].width != w {
		if b.layouts[1].width != w {
			b.layouts[1] = chatLayout{width: w}
		}
		b.layouts[0], b.layouts[1] = b.layouts[1], b.layouts[0]
	}
	return &b.layouts[0]
}

func (b *Buffer) changedBlock(i int) {
	for k := range b.layouts {
		c := &b.layouts[k]
		if i < c.blocks {
			c.blocks, c.rows = 0, 0
		}
	}
	b.dirty = true
}

func (b *Buffer) resetChatLayout() {
	b.layouts = [2]chatLayout{}
	b.dirty = true
}

func (b *Buffer) chronologicalLines(c *chatLayout, w int, th *Theme, spin int) []Line {
	out := c.lines[:c.rows]
	for i := c.blocks; i < len(b.blocks); i++ {
		out = b.appendBlock(out, i, w, th, spin)
		if i == c.blocks && !b.blocks[i].animated() {
			c.blocks, c.rows = i+1, len(out)
		}
	}
	return b.appendStream(out, c, w, th, spin)
}
