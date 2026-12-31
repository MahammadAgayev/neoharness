package scripting

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

var stateColors = map[protocol.State]string{
	protocol.StateRunning: "Run", protocol.StateBackground: "Run",
	protocol.StateWaiting: "Wait", protocol.StateFailed: "Alert",
}

// allSessions is :sessions all: every project, the one used last first, with its sessions, as
// `neoharness ls` lists them. Resolved sessions are only counted.
func allSessions(h Server, here string, now time.Time) (protocol.UIBuffer, error) {
	buf := protocol.UIBuffer{Name: "sessions-all", Title: "every session"}
	add := func(state protocol.State, spans ...protocol.WidgetSpan) {
		buf.Lines = append(buf.Lines, protocol.UILine{Spans: spans, State: state})
	}
	home, _ := os.UserHomeDir()
	ws := slices.Clone(h.Workspaces())
	slices.SortStableFunc(ws, func(a, b protocol.WorkspaceView) int { return b.LastUsed.Compare(a.LastUsed) })
	for i, w := range ws {
		sessions, err := h.Sessions(w.Name)
		if err != nil {
			return buf, err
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
	return buf, nil
}

// Ago is a time in one unit, at most three columns.
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// ShortDir is a folder with ~ for the home folder.
func ShortDir(dir, home string) string {
	if home != "" && (dir == home || strings.HasPrefix(dir, home+string(os.PathSeparator))) {
		return "~" + dir[len(home):]
	}
	return dir
}
