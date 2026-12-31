package tui

import (
	"math"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

type widgetSize struct{ w, h int }

type widget interface {
	measure(widgetSize) widgetSize
	layout(Rect) renderNode
}

// A node contains prepared rows or a Go painter. Drawing never enters Lua.
type renderNode struct {
	bounds   Rect
	rows     []styled.Line
	paint    func(viewport)
	children []renderNode
}

func (n renderNode) draw(c viewport) {
	c = c.clip(n.bounds)
	if c.bounds.W == 0 || c.bounds.H == 0 {
		return
	}
	if n.paint != nil {
		n.paint(c)
	}
	for i, row := range n.rows {
		c.line(n.bounds.X, n.bounds.Y+i, row)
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

func (b textBlock) layout(area Rect) renderNode {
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
		return widgetSize{maximum.w, b.layout(Rect{W: maximum.w, H: maximum.h}).bounds.H}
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

func (s widgetStack) layout(area Rect) renderNode {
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
	return s.layout(Rect{W: width, H: math.MaxInt}).appendRows(nil)
}

func (s widgetStack) measure(maximum widgetSize) widgetSize {
	node := s.layout(Rect{W: maximum.w, H: maximum.h})
	return widgetSize{node.bounds.W, node.bounds.H}
}

type viewport struct {
	screen *canvas
	bounds Rect
}

func (c viewport) clip(r Rect) viewport {
	x, y := max(c.bounds.X, r.X), max(c.bounds.Y, r.Y)
	right := min(c.bounds.X+c.bounds.W, r.X+r.W)
	bottom := min(c.bounds.Y+c.bounds.H, r.Y+r.H)
	c.bounds = Rect{x, y, max(0, right-x), max(0, bottom-y)}
	return c
}

func (c viewport) text(x, y int, text string, style tcell.Style) int {
	right := c.bounds.X + c.bounds.W
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		cells := graphemes.Width()
		if cells == 0 {
			continue
		}
		if x+cells > right {
			break
		}
		c.grapheme(x, y, cells, graphemes.Runes(), style)
		x += cells
	}
	return x
}

func (c viewport) grapheme(x, y, cells int, runes []rune, style tcell.Style) {
	if c.bounds.contains(x, y) && x+cells <= c.bounds.X+c.bounds.W {
		c.screen.SetContent(x, y, runes[0], runes[1:], style)
	}
}

func (c viewport) line(x, y int, row styled.Line) int {
	for _, span := range row.Prefix {
		x = c.text(x, y, span.Text, span.Style)
	}
	for _, span := range row.Spans {
		x = c.text(x, y, span.Text, span.Style)
	}
	return x
}

func (c viewport) cell(x, y int, r rune, style tcell.Style) {
	if c.bounds.contains(x, y) {
		c.screen.SetContent(x, y, r, nil, style)
	}
}

func (c viewport) fill(area Rect, r rune, style tcell.Style) {
	area = c.clip(area).bounds
	for y := area.Y; y < area.Y+area.H; y++ {
		for x := area.X; x < area.X+area.W; x++ {
			c.screen.SetContent(x, y, r, nil, style)
		}
	}
}

func (c viewport) box(area Rect, title string, border, base tcell.Style) {
	x, y := area.X, area.Y
	right, bottom := x+area.W-1, y+area.H-1
	if area.W < 2 || area.H < 2 {
		return
	}
	c.fill(area, ' ', base)
	c.fill(Rect{x + 1, y, area.W - 2, 1}, '─', border)
	c.fill(Rect{x + 1, bottom, area.W - 2, 1}, '─', border)
	c.fill(Rect{x, y + 1, 1, area.H - 2}, '│', border)
	c.fill(Rect{right, y + 1, 1, area.H - 2}, '│', border)
	c.cell(x, y, '╭', border)
	c.cell(right, y, '╮', border)
	c.cell(x, bottom, '╰', border)
	c.cell(right, bottom, '╯', border)
	if title != "" {
		c.clip(Rect{x + 2, y, area.W - 4, 1}).text(x+2, y, " "+title+" ", border)
	}
}
