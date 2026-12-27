package server

import (
	"cmp"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/workspace"
)

// costDays is how many days Cost shows, today the last.
const costDays = 14

// costTop is how many of the turns that cost the most Cost lists.
const costTop = 10

// Cost is what a workspace cost, or every workspace when the name is empty.
func (h *Server) Cost(workspaceName string) (protocol.CostReport, error) {
	h.mu.Lock()
	var spaces []*space
	if workspaceName == "" {
		for _, ws := range h.workspaces {
			spaces = append(spaces, ws)
		}
	} else {
		ws, err := h.workspace(workspaceName)
		if err != nil {
			h.mu.Unlock()
			return protocol.CostReport{}, err
		}
		spaces = []*space{ws}
	}
	out := protocol.CostReport{Sessions: []protocol.CostPart{}, Workspaces: []protocol.CostPart{}, Models: []protocol.CostPart{}, Top: []protocol.TurnCost{}}
	var names []string
	for _, ws := range spaces {
		names = append(names, ws.p.Name)
		total := 0.0
		for _, th := range ws.sessions {
			if th.t.Cost == 0 {
				continue
			}
			total += th.t.Cost
			out.Sessions = append(out.Sessions, protocol.CostPart{Workspace: ws.p.Name, Name: th.t.Name, Cost: th.t.Cost})
		}
		out.Total += total
		if workspaceName == "" && total > 0 {
			out.Workspaces = append(out.Workspaces, protocol.CostPart{Name: ws.p.Name, Cost: total})
		}
	}
	h.mu.Unlock()

	// The logs are read outside the lock: they only grow, and a turn that
	// ends meanwhile shows next time.
	now := time.Now()
	day := func(t time.Time) string { return t.Local().Format("2006-01-02") }
	days := map[string]*protocol.CostPart{}
	for i := costDays - 1; i >= 0; i-- {
		d := day(now.AddDate(0, 0, -i))
		out.Days = append(out.Days, protocol.CostPart{Name: d})
		days[d] = &out.Days[len(out.Days)-1]
	}
	models := map[string]*protocol.CostPart{}
	turns := map[[2]string]int{}
	for _, name := range names {
		log, err := workspace.Costs(name)
		if err != nil {
			return protocol.CostReport{}, err
		}
		for _, c := range log {
			c.Workspace = name
			if out.Since.IsZero() || c.At.Before(out.Since) {
				out.Since = c.At
			}
			if d, ok := days[day(c.At)]; ok {
				d.Cost += c.Cost
				if c.Plugin == "" {
					d.Turns++
				}
			}
			m := cmp.Or(c.Model, "unknown")
			if models[m] == nil {
				models[m] = &protocol.CostPart{Name: m}
			}
			models[m].Cost += c.Cost
			if c.Plugin != "" {
				if out.PluginCosts == nil {
					out.PluginCosts = make(map[string]float64)
				}
				out.PluginCosts[c.Plugin] += c.Cost
				continue
			}
			models[m].Turns++
			turns[[2]string{name, c.Session}]++
			out.Top = append(out.Top, c)
		}
	}
	out.Today = out.Days[len(out.Days)-1].Cost
	for _, m := range models {
		out.Models = append(out.Models, *m)
	}
	for i := range out.Sessions {
		out.Sessions[i].Turns = turns[[2]string{out.Sessions[i].Workspace, out.Sessions[i].Name}]
	}
	most := func(a, b protocol.CostPart) int { return cmp.Compare(b.Cost, a.Cost) }
	slices.SortFunc(out.Sessions, most)
	slices.SortFunc(out.Workspaces, most)
	slices.SortFunc(out.Models, most)
	slices.SortStableFunc(out.Top, func(a, b protocol.TurnCost) int { return cmp.Compare(b.Cost, a.Cost) })
	out.Top = out.Top[:min(len(out.Top), costTop)]
	return out, nil
}
