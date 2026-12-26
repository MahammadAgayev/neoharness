package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// Identify maps an MCP token to the session it belongs to.
func (h *Server) Identify(token string) (Identity, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id, ok := h.tokens[token]
	if !ok {
		return Identity{}, false
	}
	ws := h.workspaces[id.workspace]
	th := ws.sessions[id.session]
	return Identity{Workspace: id.workspace, Session: id.session, Role: th.t.Role}, true
}

// Whoami describes a session to itself.
func (h *Server) Whoami(workspaceName, name string) (model.SessionView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return model.SessionView{}, err
	}
	return h.view(ws, th), nil
}

// --- permissions ---

// Permission blocks until the user answers a permission request, or a rule
// answers it, or the turn ends. It returns whether the call may go ahead and,
// for a denial, the user's reason.
func (h *Server) Permission(ctx context.Context, workspaceName, name string, q agent.Permission) (bool, string) {
	h.mu.Lock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		h.mu.Unlock()
		return false, err.Error()
	}
	for _, r := range th.t.Rules {
		if r.Tool == q.Tool && q.Scope != "" && r.Scope == q.Scope {
			h.mu.Unlock()
			return true, ""
		}
	}
	h.nextPerm++
	p := &pending{
		Permission: model.Permission{ID: fmt.Sprintf("p%d", h.nextPerm), Tool: q.Tool, Detail: q.Detail, Scope: q.Scope,
			From: th.subNames[th.subCalls[q.Call]]},
		done: make(chan model.Decision, 1),
		at:   time.Now().UTC(),
	}
	th.perms = append(th.perms, p)
	th.holdTurnClock()
	h.event(ws, th, model.Event{Kind: model.EventPermission, ID: p.ID, Tool: q.Tool, Detail: q.Detail})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalPermission, ID: p.ID, Text: strings.TrimSuffix(q.Tool+": "+q.Detail, ": ")})
	h.changed(ws, th)
	h.mu.Unlock()

	var d model.Decision
	select {
	case d = <-p.done:
	case <-ctx.Done():
		d = model.Deny
		h.mu.Lock()
		h.dropPerm(ws, th, p.ID, "the turn ended")
		h.mu.Unlock()
	case <-h.ctx.Done():
		return false, "neoharness is shutting down"
	}
	return d != model.Deny, p.msg
}

// Answer resolves a pending permission request.
func (h *Server) Answer(workspaceName, name, id string, d model.Decision, msg string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if id == "" && len(th.perms) > 0 {
		id = th.perms[0].ID
	}
	var p *pending
	for _, q := range th.perms {
		if q.ID == id {
			p = q
		}
	}
	if p == nil {
		return fmt.Errorf("no pending permission %q on %s", id, name)
	}
	// With no scope, such as for a chained command, a rule would allow more
	// than the person saw, so "always" allows it this time only.
	if d == model.Always && p.Scope != "" {
		th.t.Rules = append(th.t.Rules, workspace.Rule{Tool: p.Tool, Scope: p.Scope})
	}
	p.msg = msg
	text := string(d)
	if msg != "" {
		text += ": " + msg
	}
	h.event(ws, th, model.Event{Kind: model.EventAnswer, ID: p.ID, Tool: p.Tool, Text: text})
	h.dropPerm(ws, th, p.ID, text)
	p.done <- d
	return nil
}

// dropPerm takes a permission off the session, answered or not: text says
// how it ended.
func (h *Server) dropPerm(ws *space, th *session, id, text string) {
	if !slices.ContainsFunc(th.perms, func(p *pending) bool { return p.ID == id }) {
		return
	}
	th.perms = slices.DeleteFunc(th.perms, func(p *pending) bool { return p.ID == id })
	th.holdTurnClock()
	h.note(ws, th, model.JournalEntry{Kind: model.JournalDecided, ID: id, Text: text})
	h.changed(ws, th)
}

func (h *Server) denyAll(ws *space, th *session, why string) {
	for _, p := range th.perms {
		p.msg = why
		p.done <- model.Deny
		h.note(ws, th, model.JournalEntry{Kind: model.JournalDecided, ID: p.ID, Text: "denied: " + why})
	}
	th.perms = nil
}

// --- turns ---
