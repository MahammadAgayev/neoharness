package buffers

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// A chat may be shown in two splits of different widths. Each keeps the
// rows before the first changing block, and reuses the space for its tail.
type chatLayout struct {
	width, blocks, rows int
	lines               []styled.Line
	stream              string
	streamRows          []styled.Line
}

func (b *Chat) chatLayout(w int) *chatLayout {
	if b.layouts[0].width != w {
		if b.layouts[1].width != w {
			b.layouts[1] = chatLayout{width: w}
		}
		b.layouts[0], b.layouts[1] = b.layouts[1], b.layouts[0]
	}
	return &b.layouts[0]
}

func (b *Chat) changedBlock(i int) {
	for k := range b.layouts {
		c := &b.layouts[k]
		if i < c.blocks {
			c.blocks, c.rows = 0, 0
		}
	}
	b.dirty = true
}

func (b *Chat) resetChatLayout() {
	b.layouts = [2]chatLayout{}
	b.dirty = true
}

func (b *Chat) chronologicalLines(c *chatLayout, w int, th *styled.Theme, spin int) []styled.Line {
	out := c.lines[:c.rows]
	for start := c.blocks; start < len(b.blocks); {
		turn := b.chronologicalTurn(start)
		afterStream := turn.peers > 0 && !turn.closed && !turn.hasTools && b.stream != ""
		for i := start; i < turn.end; i++ {
			if !b.blocks[i].peerMessage() {
				out = b.appendBlock(out, i, w, th, spin)
			}
			if !afterStream && i == turn.foldAfter {
				out = b.appendPeerFold(out, turn, w, th)
			}
		}
		if afterStream {
			out = b.appendStream(out, c, w, th, spin)
			return b.appendPeerFold(out, turn, w, th)
		}
		// A later tool can move the current turn's fold.
		if start == c.blocks && turn.closed && !turn.animated {
			c.blocks, c.rows = turn.end, len(out)
		}
		start = turn.end
	}
	return b.appendStream(out, c, w, th, spin)
}

type chatTurn struct {
	end, firstPeer, peers, foldAfter int
	closed, animated, hasTools       bool
}

func (b *Chat) chronologicalTurn(start int) chatTurn {
	turn := chatTurn{end: start, foldAfter: -1}
	tool, reply, body := -1, -1, -1
	for i := start; i < len(b.blocks); i++ {
		bl := b.blocks[i]
		// Consecutive inputs share a turn. An old or interrupted turn can
		// end at the next input group instead of an explicit end marker.
		if i > start && bl.kind == bMessage && b.blocks[i-1].kind != bMessage {
			turn.closed = true
			break
		}
		turn.end = i + 1
		turn.animated = turn.animated || bl.animated()
		if bl.kind == bTurnEnd || bl.kind == bError {
			turn.closed = true
			break
		}
		body = i
		switch {
		case bl.peerMessage():
			if turn.peers == 0 {
				turn.firstPeer = i
			}
			turn.peers++
		case bl.kind == bTools:
			tool = i
		case bl.kind == bText:
			reply = i
		}
	}
	turn.hasTools = tool >= 0
	if turn.peers == 0 {
		return turn
	}
	switch {
	case turn.hasTools:
		turn.foldAfter = tool
	case reply >= 0:
		turn.foldAfter = reply
	default:
		turn.foldAfter = body
	}
	return turn
}

const PeerFoldRow = "peer-fold"

func (b *Chat) appendPeerFold(out []styled.Line, turn chatTurn, w int, th *styled.Theme) []styled.Line {
	glyph := "  ▸ "
	label := "1 session message"
	if turn.peers > 1 {
		label = fmt.Sprintf("%d session messages", turn.peers)
	}
	open := b.blocks[turn.firstPeer].peerOpen
	if open {
		glyph = "  ▾ "
	}
	out = append(out, styled.Line{Block: turn.firstPeer, Item: PeerFoldRow, Msg: true, Fold: true,
		Prefix: []styled.Span{{Text: glyph, Style: th.Fg3}}, Spans: []styled.Span{{Text: label, Style: th.Fg3}}})
	if !open {
		return out
	}
	for i := turn.firstPeer; i < turn.end && b.blocks[i].kind == bMessage; i++ {
		bl := b.blocks[i]
		if !bl.peerMessage() {
			continue
		}
		for _, row := range bl.renderPeer(w, th, false) {
			row.Block = i
			out = append(out, row)
		}
	}
	return out
}
