package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// costRow starts the Item of a row of :cost that opens a session; the
// workspace and the session follow, apart by a NUL.
const costRow = "\x00cost\x00"

const costBuf = "neoharness://cost"

func shortModel(m string) string {
	m = strings.TrimPrefix(m, "claude-")
	m = strings.ReplaceAll(m, "[", " ")
	return strings.TrimSuffix(m, "]")
}

// coster is a client that adds up the cost; the server's client does.
type coster interface {
	Cost(workspace string) (model.CostReport, error)
}

// showCost fills the cost buffer with what the open workspace cost, or
// every workspace with all, and shows it in the window.
func (a *App) showCost(all bool) {
	c, ok := a.c.(coster)
	if !ok {
		a.notify("this server cannot add up the cost", a.th.Alert)
		return
	}
	ws := a.workspace
	if all || ws == "" {
		ws, all = "", true
	}
	sp, err := c.Cost(ws)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b, ok := a.bufs[costBuf]
	if !ok {
		b = newBuffer(costBuf, KindCost)
		a.bufs[costBuf] = b
	}
	b.Workspace = ws
	b.SetLines(a.costLines(sp, all))
	a.cur.show(b)
	a.cur.Follow = false
}

func money(n float64) string {
	if n > 0 && n < 0.01 {
		return "<$0.01"
	}
	return fmt.Sprintf("$%.2f", n)
}

func (a *App) costLines(sp model.CostReport, all bool) []Line {
	th := a.th
	in := []Span{{" ", th.Fg}}
	line := func(spans ...Span) Line { return Line{Prefix: in, Spans: spans} }
	head := func(s string) []Line { return []Line{{}, line(Span{s, th.Fg3})} }
	if sp.Total == 0 {
		return []Line{line(Span{"nothing spent yet", th.Fg3})}
	}
	fortnight := 0.0
	for _, d := range sp.Days {
		fortnight += d.Cost
	}
	out := []Line{line(
		Span{money(sp.Total), th.Fg.Bold(true)}, Span{" in all    ", th.Fg2},
		Span{money(sp.Today), th.Fg.Bold(true)}, Span{" today    ", th.Fg2},
		Span{money(fortnight), th.Fg.Bold(true)}, Span{" last 14 days", th.Fg2},
	)}
	for _, plugin := range slices.Sorted(maps.Keys(sp.PluginCosts)) {
		out = append(out, line(Span{money(sp.PluginCosts[plugin]) + " for " + plugin, th.Fg3}))
	}

	// The days as one row of bars, eighths of a cell high, today last.
	out = append(out, head("last 14 days")...)
	top := 0.0
	for _, d := range sp.Days {
		top = max(top, d.Cost)
	}
	const levels = " ▁▂▃▄▅▆▇█"
	var bars, names []Span
	for i, d := range sp.Days {
		st := th.Accent
		if i < len(sp.Days)-1 {
			st = th.Fg2
		}
		n := 0
		if top > 0 && d.Cost > 0 {
			n = max(1, int(d.Cost/top*8+0.5))
		}
		bars = append(bars, Span{strings.Repeat(string([]rune(levels)[n]), 2) + " ", st})
		day, _ := time.ParseInLocation("2006-01-02", d.Name, time.Local)
		names = append(names, Span{day.Format("Mon")[:2] + " ", th.Fg3})
	}
	out = append(out, line(bars...), line(names...))

	bar := func(parts []model.CostPart, prefix bool) []Line {
		top, nameW := 0.0, 0
		label := func(p model.CostPart) string {
			if prefix && p.Workspace != "" {
				return p.Workspace + " · " + p.Name
			}
			return p.Name
		}
		for _, p := range parts {
			top, nameW = max(top, p.Cost), max(nameW, width(label(p)))
		}
		var lines []Line
		for _, p := range parts {
			n := 1
			if top > 0 {
				n = max(1, int(p.Cost/top*24+0.5))
			}
			l := line(Span{pad(label(p), nameW+2), th.Fg}, Span{pad(strings.Repeat("━", n), 26), th.Accent}, Span{money(p.Cost), th.Fg2})
			if p.Workspace != "" {
				l.Item = costRow + p.Workspace + "\x00" + p.Name
			}
			lines = append(lines, l)
		}
		return lines
	}
	if all {
		out = append(out, head("by project")...)
		ws := make([]model.CostPart, len(sp.Workspaces))
		for i, p := range sp.Workspaces {
			ws[i] = model.CostPart{Workspace: p.Name, Name: model.Coordinator, Cost: p.Cost}
		}
		// A project's row holds the name of its coordinator; it shows by its name.
		for i, l := range bar(ws, false) {
			l.Spans[0].Text = pad(sp.Workspaces[i].Name, width(l.Spans[0].Text))
			out = append(out, l)
		}
		out = append(out, head("sessions that cost the most")...)
		out = append(out, bar(sp.Sessions[:min(len(sp.Sessions), 10)], true)...)
	} else {
		out = append(out, head("by session")...)
		out = append(out, bar(sp.Sessions, false)...)
	}
	if len(sp.Models) > 0 {
		out = append(out, head("by model")...)
		models := make([]model.CostPart, len(sp.Models))
		for i, p := range sp.Models {
			models[i] = model.CostPart{Name: shortModel(p.Name), Cost: p.Cost}
		}
		out = append(out, bar(models, false)...)
	}
	if len(sp.Top) > 0 {
		out = append(out, head("turns that cost the most")...)
		nameW := 0
		name := func(t model.TurnCost) string {
			if all {
				return t.Workspace + " · " + t.Session
			}
			return t.Session
		}
		for _, t := range sp.Top {
			nameW = max(nameW, width(name(t)))
		}
		for _, t := range sp.Top {
			l := line(
				Span{pad(name(t), nameW+2), th.Fg},
				Span{t.At.Local().Format("Jan 2 15:04") + "  ", th.Fg3},
				Span{pad(shortModel(t.Model), 12), th.Fg3},
				Span{money(t.Cost), th.Fg2},
			)
			l.Item = costRow + t.Workspace + "\x00" + t.Session
			out = append(out, l)
		}
	}
	if !sp.Since.IsZero() {
		out = append(out, Line{}, line(Span{"days, models and turns since " + sp.Since.Local().Format("Jan 2") + ", when the log began", th.Fg3}))
	}
	return out
}

// openCostRow opens the session a row of :cost names, when it is this
// project's.
func (a *App) openCostRow(item string) {
	ws, session, _ := strings.Cut(strings.TrimPrefix(item, costRow), "\x00")
	if ws != a.workspace {
		a.notify("run neoharness in the folder of "+ws+" to open it", a.th.Fg3)
		return
	}
	a.showSession(session)
}
