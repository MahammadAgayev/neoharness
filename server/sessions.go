package server

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// Resolve closes a session. A running turn is cancelled and queued messages
// are dropped. The coordinator cannot be resolved.
func (h *Server) Resolve(workspaceName, by, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if th.t.Role == model.RoleCoordinator {
		return errors.New("the coordinator cannot be resolved")
	}
	if th.t.Resolved {
		return nil
	}
	t := th.t
	t.Resolved = true
	t.Queue = []workspace.Message{}
	t.WakeAt, t.WakeNote = time.Time{}, ""
	h.armWake(ws, th)
	if th.cancel != nil {
		th.cancel()
	}
	h.denyAll(ws, th, "the session was resolved")
	h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Resolved by " + by})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalResolved, Text: by})
	h.changed(ws, th)
	return nil
}

// Delete removes a session and its transcript for good. A running turn is
// stopped.
func (h *Server) Delete(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	th.deleted = true
	th.t.Queue = nil
	if th.wake != nil {
		th.wake.Stop()
	}
	if th.cancel != nil {
		th.cancel()
	}
	h.denyAll(ws, th, "the session was deleted")
	delete(ws.sessions, name)
	delete(h.tokens, th.t.Token)
	// A new session may take the name; it must not take what waited.
	ws.journal = slices.DeleteFunc(ws.journal, func(e model.JournalEntry) bool { return e.Session == name })
	_ = workspace.SaveJournal(workspaceName, ws.journal)
	if err := workspace.DeleteSession(workspaceName, name); err != nil {
		return err
	}
	h.publish(model.Update{Kind: model.UpdateDeleted, Workspace: workspaceName, Session: name})
	h.publishWaits()
	h.publishWorkspace(ws)
	return nil
}

// Reopen brings a resolved session back. It keeps its Claude session, so it
// remembers everything before it was resolved.
func (h *Server) Reopen(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if th.t.Resolved {
		h.reopen(ws, th, "")
	}
	return nil
}

// reopen brings a resolved session back; by names who did, empty for the
// person.
func (h *Server) reopen(ws *space, th *session, by string) {
	th.t.Resolved = false
	th.t.AgentTurns = 0
	text := "Reopened"
	if by != "" {
		text = "Reopened by " + by
	}
	h.event(ws, th, model.Event{Kind: model.EventNote, Text: text})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalReopened, Text: by})
	h.changed(ws, th)
}

// reopenMode is the workspace's ReopenCompact, else the config's.
func (h *Server) reopenMode(ws *space) string {
	for _, m := range []string{ws.p.ReopenCompact, h.cfg.ReopenCompact} {
		if m != "" {
			return m
		}
	}
	return ReopenAsk
}

// autoCompact is the workspace's AutoCompact, else the config's.
func (h *Server) autoCompact(ws *space) int {
	if n, err := strconv.Atoi(ws.p.AutoCompact); err == nil {
		return n
	}
	return h.cfg.AutoCompact
}

// textWidth is the workspace's TextWidth, else the config's.
func (h *Server) textWidth(ws *space) int {
	if n, err := strconv.Atoi(ws.p.TextWidth); err == nil {
		return n
	}
	return h.cfg.TextWidth
}

// autoCompactDue says whether a session's next turn is to be a /compact
// first, and how full its context is. kick asks it, so it runs only
// between turns, with no card or question waiting.
func (h *Server) autoCompactDue(ws *space, th *session) (int, bool) {
	t := th.t
	limit := h.autoCompact(ws)
	if limit <= 0 || th.autoTried || !t.Started || t.ContextWindow <= 0 || slices.ContainsFunc(t.Queue, func(m workspace.Message) bool { return m.Compact }) {
		return 0, false
	}
	pct := t.Context * 100 / t.ContextWindow
	return pct, pct >= limit
}

// compactReopened readies a session the coordinator reopened, before its
// message is queued. Every turn sends the whole context again, so a session
// past CompactWarn is costly to go on with: it compacts first, or the
// message waits for the person to choose.
func (h *Server) compactReopened(ws *space, th *session) {
	t := th.t
	if h.cfg.CompactWarn <= 0 || t.ContextWindow <= 0 || !t.Started || th.busy {
		return
	}
	pct := t.Context * 100 / t.ContextWindow
	if pct < h.cfg.CompactWarn {
		return
	}
	switch h.reopenMode(ws) {
	case ReopenOff:
	case ReopenCompact:
		t.Queue = append(t.Queue, workspace.Message{From: model.User, At: time.Now().UTC(), Compact: true, Shown: true})
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: fmt.Sprintf("Context %d%% full: compacting before the coordinator's message.", pct)})
	default:
		// The person chooses here; auto compact does not choose for them.
		th.autoTried = true
		q := fmt.Sprintf("context %d%% full · /compact first, or send the message as is", pct)
		h.note(ws, th, model.JournalEntry{Kind: model.JournalPaused, Text: q})
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Paused: " + q + "."})
	}
}

// Recap keeps where a session's work stands, for the person to read when
// they come back, and for the coordinator's board.
func (h *Server) Recap(workspaceName, name, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	th.t.Recap, th.t.RecapAt = oneline.Cut(text, replyLimit), time.Now().UTC()
	th.recapped = true
	h.note(ws, th, model.JournalEntry{Kind: model.JournalRecap, Text: th.t.Recap})
	h.changed(ws, th)
	return nil
}
