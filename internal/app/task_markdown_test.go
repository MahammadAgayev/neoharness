package app

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func TestDoneTasksAreStruckThroughInChatsAndArtifacts(t *testing.T) {
	th := styled.NewTheme(256)
	src := "- [x] ship the `fix`\n- [ ] write the docs\n"
	for name, lines := range map[string][]styled.Line{
		"chat":     styled.RenderMarkdown(src, 80, th, nil),
		"artifact": docRows(src, 80, th),
	} {
		struck := map[string]bool{}
		for _, l := range lines {
			for _, sp := range l.Spans {
				_, _, attr := sp.Style.Decompose()
				struck[strings.TrimSpace(sp.Text)] = attr&tcell.AttrStrikeThrough != 0
			}
		}
		if !struck["ship the fix"] {
			t.Errorf("%s: a done task is struck through, code too: %v", name, struck)
		}
		if struck["write the docs"] {
			t.Errorf("%s: an open task is not struck through", name)
		}
	}
}
