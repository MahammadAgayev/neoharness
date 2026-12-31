package app

import (
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/styled"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

func TestWidgetClipsWholeGlyphsAtBothEdges(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	c := tui.New(screen)
	c.Clear()
	block := func(x, y int, text string) renderNode {
		part := textBlock{rows: []styled.Line{{Spans: []styled.Span{{Text: text, Style: tcell.StyleDefault}}}}}
		return part.layout(styled.Rect{X: x, Y: y, W: 6, H: 1})
	}
	node := renderNode{bounds: styled.Rect{X: 2, Y: 0, W: 4, H: 1}, children: []renderNode{
		block(1, 0, "界ab"),
		block(5, 0, "界"),
		block(3, 1, "below"),
	}}
	node.draw(c.In(styled.Rect{X: 0, Y: 0, W: 10, H: 3}))
	c.Show()
	for _, want := range []struct {
		x, y int
		r    rune
	}{{1, 0, ' '}, {2, 0, ' '}, {3, 0, 'a'}, {4, 0, 'b'}, {5, 0, ' '}, {3, 1, ' '}} {
		if got, _, _, _ := screen.GetContent(want.x, want.y); got != want.r {
			t.Errorf("cell (%d,%d) = %q, want %q", want.x, want.y, got, want.r)
		}
	}
}
