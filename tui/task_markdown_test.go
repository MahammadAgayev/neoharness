package tui

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
)

func TestDoneTasksAreStruckThroughInChatsAndArtifacts(t *testing.T) {
	th := newTheme(256)
	src := "- [x] ship the `fix`\n- [ ] write the docs\n"
	for name, lines := range map[string][]Line{
		"chat":     renderMarkdown(src, 80, th, nil),
		"artifact": docRows(model.Artifact{Name: "doc", Session: "api", Version: 1}, src, 80, th),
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
