package server

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// derive computes the visible state. A pending permission outranks a running
// turn, because it is the reason the turn is not moving.
func (th *session) derive() protocol.State {
	t := th.t
	switch {
	case t.Resolved:
		return protocol.StateResolved
	case len(th.perms) > 0:
		return protocol.StateWaiting
	case th.canStop():
		return protocol.StateRunning
	case th.f.hold != nil:
		return protocol.StateWaiting
	case len(t.Queue) > 0:
		return protocol.StateRunning
	case failed(th):
		return protocol.StateFailed
	// When the work ends, the agent starts a turn to read it: until then
	// the session is not done.
	case th.run != nil:
		return protocol.StateBackground
	}
	return protocol.StateIdle
}

// changed saves a session and tells subscribers. Callers hold h.mu.
func (h *Server) changed(ws *space, th *session) {
	if th.deleted {
		return
	}
	if s := th.derive(); s != th.state {
		th.state = s
		th.t.Since = time.Now().UTC()
	}
	h.saved(ws.p.Name, store.SaveSession(ws.p.Name, th.t))
	v := h.view(ws, th)
	h.publish(protocol.Update{Kind: protocol.UpdateSession, Workspace: ws.p.Name, Session: th.t.Name, View: &v})
	h.publishWorkspace(ws)
	h.publishWaits()
}

func (h *Server) publishWorkspace(ws *space) {
	s := h.summary(ws)
	h.publish(protocol.Update{Kind: protocol.UpdateWorkspace, Workspace: ws.p.Name, Summary: &s})
}

// saveNoticeEvery is the least time between two notices of a failed save: a
// full disk fails every one.
const saveNoticeEvery = time.Minute

// saved tells the clients when a save failed, as the work goes on in memory
// and a restart would lose it. Callers hold h.mu.
func (h *Server) saved(workspace string, err error) {
	if err == nil || len(h.subs) == 0 || time.Since(h.saveNotice) < saveNoticeEvery {
		return
	}
	h.saveNotice = time.Now()
	h.publish(protocol.Update{Kind: protocol.UpdateNotice, Workspace: workspace, Alert: true, Text: "not saved, a restart loses it: " + err.Error()})
}

// event appends to a transcript and tells subscribers. Callers hold h.mu.
func (h *Server) event(ws *space, th *session, e protocol.Event) {
	if th.deleted {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	offset, err := store.AppendEvent(ws.p.Name, th.t.Name, e)
	h.saved(ws.p.Name, err)
	e.Offset = offset
	h.publish(protocol.Update{Kind: protocol.UpdateEvent, Workspace: ws.p.Name, Session: th.t.Name, Event: &e})
}

// Subscribe returns a channel of every update from now on. A subscriber that
// falls too far behind has its channel closed, so it can reconnect and read
// state afresh instead of showing a transcript with holes in it.
func (h *Server) Subscribe() (<-chan protocol.Update, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.nextSub
	h.nextSub++
	ch := make(chan protocol.Update, 4096)
	h.subs[id] = ch
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if c, ok := h.subs[id]; ok {
			delete(h.subs, id)
			close(c)
		}
	}
}

func (h *Server) publish(u protocol.Update) {
	for id, ch := range h.subs {
		select {
		case ch <- u:
		default:
			delete(h.subs, id)
			close(ch)
		}
	}
}

// unshown are the queued messages that are not in the transcript yet.
func unshown(q []entities.Message) []protocol.Event {
	var out []protocol.Event
	for _, m := range q {
		if !m.Shown {
			out = append(out, protocol.Event{At: m.At, Kind: protocol.EventMessage, From: m.From, Text: m.Text})
		}
	}
	return out
}

func (h *Server) view(ws *space, th *session) protocol.SessionView {
	t := th.t
	v := protocol.SessionView{
		Plugins:            th.pluginState(),
		Widgets:            th.widgets,
		Workspace:          ws.p.Name,
		Name:               t.Name,
		Location:           t.Location,
		State:              th.state,
		Queued:             len(t.Queue),
		Background:         th.background,
		Subagents:          slices.Sorted(maps.Keys(th.subagents)),
		Pending:            unshown(t.Queue),
		Reply:              t.Reply,
		WakeAt:             t.WakeAt,
		Model:              t.Model,
		Context:            t.Context,
		ContextWindow:      h.contextWindow(ws, t),
		ContextBudget:      h.defaults(ws).ContextWindow,
		ModelContextWindow: t.ModelContextWindow,
		Branch:             th.branch,
		Since:              t.Since,
		UpdatedAt:          t.UpdatedAt,
		CreatedAt:          t.CreatedAt,
	}
	if th.run != nil && th.run.clock != nil {
		v.Turn = th.run.id
	}
	v.Agent = h.agentOf(ws)
	switch {
	case len(th.perms) > 0:
		p := th.perms[0].Permission
		v.Permission = &p
		v.Waiting = "permission"
	case th.f.hold != nil:
		v.Waiting = "paused"
	}
	v.Can = th.can()
	return v
}

// canStop says a turn runs that Stop can end.
func (th *session) canStop() bool { return th.run != nil && th.run.clock != nil }

// takeBackAt is the person's last message in the running turn, which
// TakeBack takes back; -1 when there is none.
func (th *session) takeBackAt() int {
	if !th.canStop() {
		return -1
	}
	i := len(th.t.InFlight) - 1
	for i >= 0 && (th.t.InFlight[i].From != protocol.User || th.t.InFlight[i].Compact) {
		i--
	}
	return i
}

// can is what can be done to the session now, by the rules Stop, TakeBack
// and Answer act on.
func (th *session) can() []string {
	var out []string
	if th.canStop() {
		out = append(out, protocol.CanStop)
	}
	if th.takeBackAt() >= 0 {
		out = append(out, protocol.CanTakeBack)
	}
	if len(th.perms) > 0 {
		out = append(out, protocol.CanAnswer)
		if th.perms[0].Scope != "" {
			out = append(out, protocol.CanAlways)
		}
	}
	return out
}

func (h *Server) views(ws *space) []protocol.SessionView {
	out := make([]protocol.SessionView, 0, len(ws.sessions))
	for _, th := range ws.sessions {
		out = append(out, h.view(ws, th))
	}
	slices.SortFunc(out, func(a, b protocol.SessionView) int {
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out
}

func (h *Server) summary(ws *space) protocol.WorkspaceView {
	var all []entities.Workspace
	for _, w := range h.workspaces {
		all = append(all, w.p)
	}
	v := protocol.WorkspaceView{
		Name:        ws.p.Name,
		Label:       ws.p.Label(all),
		Pin:         ws.p.Pin,
		CreatedAt:   ws.p.CreatedAt,
		Counts:      map[protocol.State]int{},
		Activity:    make([]int, 24),
		Agent:       h.agentOf(ws),
		AgentNames:  slices.Sorted(maps.Keys(h.cfg.Agents)),
		AutoCompact: h.autoCompact(ws),
		TextWidth:   h.textWidth(ws),
	}
	now := time.Now()
	for _, th := range ws.sessions {
		v.Counts[th.state]++
		if th.canStop() || th.state == protocol.StateBackground {
			v.Live++
		}
		if th.t.UpdatedAt.After(v.LastUsed) {
			v.LastUsed = th.t.UpdatedAt
		}
		for _, at := range th.t.Turns {
			if age := int(now.Sub(at).Hours()); age >= 0 && age < 24 {
				v.Activity[23-age]++
			}
		}
	}
	return v
}

// readBranch reads a session's git branch in the background, as callers hold
// h.mu.
func (h *Server) readBranch(ws *space, th *session) {
	if h.cfg.Branch == nil {
		return
	}
	loc := th.t.Location
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
		defer cancel()
		b, err := h.cfg.Branch(ctx, loc)
		if err != nil {
			b = ""
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if th.branch != b {
			th.branch = b
			h.changed(ws, th)
		}
	}()
}
