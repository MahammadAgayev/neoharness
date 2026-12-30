package tui

import (
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func TestWidgetClipsWholeGlyphsAtBothEdges(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	c := newCanvas(screen)
	c.Clear()
	block := func(x, y int, text string) renderNode {
		part := textBlock{rows: []styled.Line{{Spans: []styled.Span{{Text: text, Style: tcell.StyleDefault}}}}}
		return part.layout(Rect{x, y, 6, 1})
	}
	node := renderNode{bounds: Rect{2, 0, 4, 1}, children: []renderNode{
		block(1, 0, "界ab"),
		block(5, 0, "界"),
		block(3, 1, "below"),
	}}
	node.draw(viewport{c, Rect{0, 0, 10, 3}})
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
