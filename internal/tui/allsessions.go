package tui

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

const allSessionsBuf = "neoharness://sessions-all"

// showAllSessions shows every project and its sessions in the window, as
// neoharness ls lists them. It is read-only and holds the moment it opened.
func (a *App) showAllSessions() {
	ws, err := a.c.Workspaces()
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	ws = slices.Clone(ws)
	slices.SortStableFunc(ws, func(x, y protocol.WorkspaceView) int { return y.LastUsed.Compare(x.LastUsed) })
	sessions := map[string][]protocol.SessionView{}
	for _, w := range ws {
		if sessions[w.Name], err = a.c.Sessions(w.Name); err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
	}
	b, ok := a.bufs[allSessionsBuf]
	if !ok {
		b = newBuffer(allSessionsBuf, KindAllSessions)
		a.bufs[allSessionsBuf] = b
	}
	b.SetLines(a.allSessionsLines(ws, sessions))
	a.cur.show(b)
	a.cur.Follow = false
}

func (a *App) allSessionsLines(ws []protocol.WorkspaceView, sessions map[string][]protocol.SessionView) []Line {
	th := a.th
	in := []Span{{" ", th.Fg}}
	if len(ws) == 0 {
		return []Line{{Prefix: in, Spans: []Span{{"no projects yet", th.Fg3}}}}
	}
	home, _ := os.UserHomeDir()
	now := a.now()
	var out []Line
	for i, w := range ws {
		if i > 0 {
			out = append(out, Line{})
		}
		dir := w.Pin
		if home != "" && (dir == home || strings.HasPrefix(dir, home+string(os.PathSeparator))) {
			dir = "~" + dir[len(home):]
		}
		nameSt := th.Fg2
		if w.Name == a.workspace {
			nameSt = th.Fg.Bold(true)
		}
		out = append(out, Line{Prefix: in, Spans: []Span{{w.Shown() + "  ", nameSt}, {dir, th.Fg3}}})
		nameW, resolved := 0, 0
		for _, v := range sessions[w.Name] {
			nameW = max(nameW, width(v.Name))
		}
		for _, v := range sessions[w.Name] {
			if v.State == protocol.StateResolved {
				resolved++
				continue
			}
			spans := []Span{{"  " + stateGlyph(v.State) + " ", th.state(v.State)}, {pad(v.Name, nameW+2), th.Fg}}
			if !v.UpdatedAt.IsZero() {
				spans = append(spans, Span{ago(now.Sub(v.UpdatedAt)), th.Fg3})
			}
			out = append(out, Line{Prefix: in, Spans: spans})
		}
		if resolved > 0 {
			out = append(out, Line{Prefix: in, Spans: []Span{{"  " + strconv.Itoa(resolved) + " resolved", th.Fg3}}})
		}
	}
	return out
}
