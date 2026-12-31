package app

import (
	"math"

	"github.com/MahammadAgayev/neoharness/internal/styled"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

type widgetSize struct{ w, h int }

type widget interface {
	measure(widgetSize) widgetSize
	layout(styled.Rect) renderNode
}

// A node contains prepared rows or a Go painter. Drawing never enters Lua.
type renderNode struct {
	bounds   styled.Rect
	rows     []styled.Line
	paint    func(tui.Viewport)
	children []renderNode
}

func (n renderNode) draw(c tui.Viewport) {
	c = c.Clip(n.bounds)
	if c.Bounds.W == 0 || c.Bounds.H == 0 {
		return
	}
	if n.paint != nil {
		n.paint(c)
	}
	for i, row := range n.rows {
		c.Line(n.bounds.X, n.bounds.Y+i, row)
	}
	for _, child := range n.children {
		child.draw(c)
	}
}

// The transcript consumes the same laid-out rows for scrolling and Vim motions.
func (n renderNode) appendRows(out []styled.Line) []styled.Line {
	out = append(out, n.rows...)
	for _, child := range n.children {
		out = child.appendRows(out)
	}
	return out
}

type textBlock struct {
	rows []styled.Line
	wrap bool
}

func (b textBlock) layout(area styled.Rect) renderNode {
	rows := b.rows
	if b.wrap {
		rows = nil
		for _, row := range b.rows {
			lines := styled.Wrap(row.Spans, max(area.W, 1), row.Prefix, nil)
			if len(lines) == 0 {
				lines = []styled.Line{row}
			}
			for i := range lines {
				lines[i].Widget, lines[i].Item = row.Widget, row.Item
			}
			rows = append(rows, lines...)
		}
	}
	rows = rows[:min(len(rows), area.H)]
	area.H = len(rows)
	return renderNode{bounds: area, rows: rows}
}

func (b textBlock) measure(maximum widgetSize) widgetSize {
	if b.wrap {
		return widgetSize{maximum.w, b.layout(styled.Rect{W: maximum.w, H: maximum.h}).bounds.H}
	}
	w := 0
	for _, row := range b.rows {
		cells := row.PrefixWidth()
		for _, span := range row.Spans {
			cells += styled.Width(span.Text)
		}
		w = max(w, cells)
	}
	return widgetSize{min(maximum.w, w), min(maximum.h, len(b.rows))}
}

type widgetStack struct {
	children []widget
	gap      int
}

func (s widgetStack) layout(area styled.Rect) renderNode {
	node := renderNode{bounds: area}
	rest := area
	for _, child := range s.children {
		if rest.H == 0 {
			break
		}
		if len(node.children) != 0 && s.gap != 0 {
			gap := min(s.gap, rest.H)
			node.children = append(node.children, textBlock{rows: make([]styled.Line, gap)}.layout(rest))
			rest.Y, rest.H = rest.Y+gap, rest.H-gap
		}
		placed := child.layout(rest)
		node.children = append(node.children, placed)
		rest.Y, rest.H = rest.Y+placed.bounds.H, rest.H-placed.bounds.H
	}
	node.bounds.H -= rest.H
	return node
}

func (s widgetStack) lines(width int) []styled.Line {
	return s.layout(styled.Rect{W: width, H: math.MaxInt}).appendRows(nil)
}

func (s widgetStack) measure(maximum widgetSize) widgetSize {
	node := s.layout(styled.Rect{W: maximum.w, H: maximum.h})
	return widgetSize{node.bounds.W, node.bounds.H}
}
