package buffers

import "github.com/MahammadAgayev/neoharness/internal/styled"

// turnLines renders tools after the reply without changing the transcript.
// A footer keeps the first tool block's ID, so the usual fold and tool
// navigation still work.
func (b *Chat) turnLines(c *chatLayout, w int, th *styled.Theme, spin int) ([]styled.Line, bool) {
	out := c.lines[:c.rows]
	stable := true
	first := -1
	var tools []toolCall
	flush := func(status string, running bool) {
		fold := block{tools: tools, open: b.blocks[first].open}
		rows := fold.renderTools(w, th, spin)
		if running {
			rows[0].Prefix = []styled.Span{{Text: "  " + styled.Spinner[spin%len(styled.Spinner)] + " ", Style: th.Accent}}
			last := tools[len(tools)-1]
			preview := styled.Flatten(shortTool(last.tool) + " " + ShortTools(last.detail))
			status = styled.Truncate(preview, w-rows[0].PrefixWidth()-styled.Width(rows[0].Text())-styled.Width(" · "))
		}
		if status != "" {
			rows[0].Spans = append(rows[0].Spans, styled.Span{Text: " · " + status, Style: th.Fg3})
		}
		out = append(out, styled.Line{Block: first})
		for _, row := range rows {
			row.Block = first
			out = append(out, row)
		}
		first, tools = -1, nil
	}
	for i := c.blocks; i < len(b.blocks); i++ {
		bl := b.blocks[i]
		switch bl.kind {
		case bTools:
			if first < 0 {
				first = i
			}
			tools = append(tools, bl.tools...)
			continue
		case bMessage:
			// Interrupted turns and old transcripts may have no end marker.
			if first >= 0 {
				flush("", false)
			}
		case bTurnEnd:
			if first >= 0 {
				flush(bl.text, false)
				if stable {
					c.blocks, c.rows = i+1, len(out)
				}
				continue
			}
		}
		stable = stable && !bl.animated()
		out = b.appendBlock(out, i, w, th, spin)
		if bl.kind == bError && first >= 0 {
			flush("", false)
		}
		if stable && first < 0 {
			c.blocks, c.rows = i+1, len(out)
		}
	}
	out = b.appendStream(out, c, w, th, spin)
	hasFooter := first >= 0
	if hasFooter {
		flush("", b.working)
	}
	return out, hasFooter
}
