package pages

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

var stateColors = map[protocol.State]string{
	protocol.StateRunning: "Run", protocol.StateBackground: "Run",
	protocol.StateWaiting: "Wait", protocol.StateFailed: "Alert",
}

// projects is every project, the one used last first, with its sessions, as
// `neoharness ls` lists them. Resolved sessions are only counted.
func projects(src Source, here string, now time.Time) (protocol.UIPage, error) {
	page := protocol.UIPage{Name: "sessions-all", Title: "every session"}
	add := func(state protocol.State, spans ...protocol.WidgetSpan) {
		page.Rows = append(page.Rows, protocol.UIPageRow{Spans: spans, State: state})
	}
	home, _ := os.UserHomeDir()
	ws := slices.Clone(src.Workspaces())
	slices.SortStableFunc(ws, func(a, b protocol.WorkspaceView) int { return b.LastUsed.Compare(a.LastUsed) })
	for i, w := range ws {
		sessions, err := src.Sessions(w.Name)
		if err != nil {
			return page, err
		}
		if i > 0 {
			add("")
		}
		name := protocol.WidgetSpan{Text: w.Shown() + "  ", HL: "Fg2"}
		if w.Name == here {
			name.HL, name.Bold = "Fg", true
		}
		add("", name, protocol.WidgetSpan{Text: ShortDir(w.Pin, home), HL: "Fg3"})
		wide, resolved := 0, 0
		for _, v := range sessions {
			wide = max(wide, len(v.Name))
		}
		for _, v := range sessions {
			if v.State == protocol.StateResolved {
				resolved++
				continue
			}
			color := stateColors[v.State]
			if color == "" {
				color = "Fg3"
			}
			add(v.State,
				protocol.WidgetSpan{Text: "  %s ", Field: "glyph", HL: color},
				protocol.WidgetSpan{Text: fmt.Sprintf("%-*s", wide+2, v.Name), HL: "Fg"},
				protocol.WidgetSpan{Text: Ago(now.Sub(v.UpdatedAt)), HL: "Fg3"})
		}
		if resolved > 0 {
			add("", protocol.WidgetSpan{Text: fmt.Sprintf("  %d resolved", resolved), HL: "Fg3"})
		}
	}
	return page, nil
}
