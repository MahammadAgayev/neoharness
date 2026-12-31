package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

type Rect = styled.Rect

// Viewport is an area of the screen. What is drawn in it stays in it.
type Viewport struct {
	Screen *Screen
	Bounds Rect
}

// In is the area r of the screen.
func (c *Screen) In(r Rect) Viewport { return Viewport{c, r} }

func (c Viewport) Clip(r Rect) Viewport {
	x, y := max(c.Bounds.X, r.X), max(c.Bounds.Y, r.Y)
	right := min(c.Bounds.X+c.Bounds.W, r.X+r.W)
	bottom := min(c.Bounds.Y+c.Bounds.H, r.Y+r.H)
	c.Bounds = Rect{X: x, Y: y, W: max(0, right-x), H: max(0, bottom-y)}
	return c
}

func (c Viewport) Text(x, y int, text string, style tcell.Style) int {
	right := c.Bounds.X + c.Bounds.W
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		cells := graphemes.Width()
		if cells == 0 {
			continue
		}
		if x+cells > right {
			break
		}
		c.Grapheme(x, y, cells, graphemes.Runes(), style)
		x += cells
	}
	return x
}

func (c Viewport) Grapheme(x, y, cells int, runes []rune, style tcell.Style) {
	if c.Bounds.Contains(x, y) && x+cells <= c.Bounds.X+c.Bounds.W {
		c.Screen.SetContent(x, y, runes[0], runes[1:], style)
	}
}

func (c Viewport) Line(x, y int, row styled.Line) int {
	for _, span := range row.Prefix {
		x = c.Text(x, y, span.Text, span.Style)
	}
	for _, span := range row.Spans {
		x = c.Text(x, y, span.Text, span.Style)
	}
	return x
}

func (c Viewport) Cell(x, y int, r rune, style tcell.Style) {
	if c.Bounds.Contains(x, y) {
		c.Screen.SetContent(x, y, r, nil, style)
	}
}

func (c Viewport) Fill(area Rect, r rune, style tcell.Style) {
	area = c.Clip(area).Bounds
	for y := area.Y; y < area.Y+area.H; y++ {
		for x := area.X; x < area.X+area.W; x++ {
			c.Screen.SetContent(x, y, r, nil, style)
		}
	}
}

func (c Viewport) Box(area Rect, title string, border, base tcell.Style) {
	x, y := area.X, area.Y
	right, bottom := x+area.W-1, y+area.H-1
	if area.W < 2 || area.H < 2 {
		return
	}
	c.Fill(area, ' ', base)
	c.Fill(Rect{X: x + 1, Y: y, W: area.W - 2, H: 1}, '─', border)
	c.Fill(Rect{X: x + 1, Y: bottom, W: area.W - 2, H: 1}, '─', border)
	c.Fill(Rect{X: x, Y: y + 1, W: 1, H: area.H - 2}, '│', border)
	c.Fill(Rect{X: right, Y: y + 1, W: 1, H: area.H - 2}, '│', border)
	c.Cell(x, y, '╭', border)
	c.Cell(right, y, '╮', border)
	c.Cell(x, bottom, '╰', border)
	c.Cell(right, bottom, '╯', border)
	if title != "" {
		c.Clip(Rect{X: x + 2, Y: y, W: area.W - 4, H: 1}).Text(x+2, y, " "+title+" ", border)
	}
}
