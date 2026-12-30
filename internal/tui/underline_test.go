package tui

import (
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func TestAFailedToolHasAnAlertUndercurlAndLinksADottedLine(t *testing.T) {
	th := styled.NewTheme(256)
	b := newBuffer("c", KindChat, &Chat{})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Bash", Detail: "go test ./...", ID: "t1"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, ID: "t1", Exit: 1, Text: "exit status 1"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	for i, bl := range b.Chat().blocks {
		if bl.kind == bTools {
			b.Toggle(i)
		}
	}
	found := false
	for _, l := range b.Lines(80, th, 0) {
		for _, sp := range l.Spans {
			if sp.Text == "  go test ./..." {
				found = true
				if sp.Style.GetUnderlineStyle() != tcell.UnderlineStyleCurly || sp.Style.GetUnderlineColor() != styled.Foreground(th.Alert) {
					t.Fatal("the failed call's command should have an alert undercurl")
				}
			}
		}
	}
	if !found {
		t.Fatal("the open fold should show the failed command")
	}
	if st := styled.LinkStyle(th, "https://x.dev"); st.GetUnderlineStyle() != tcell.UnderlineStyleDotted || st.GetUnderlineColor() != styled.Foreground(th.Run) {
		t.Fatal("a link has a dotted underline in run")
	}
}
