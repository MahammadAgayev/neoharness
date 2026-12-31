package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// waitsOf is what waits on the person in one session: what its journal
// opened and nothing closed since.
func waitsOf(ws *space, th *session) []protocol.Wait {
	var out []protocol.Wait
	add := func(kind protocol.WaitKind, id string, e protocol.JournalEntry) {
		out = append(out, protocol.Wait{Workspace: ws.p.Name, Session: th.t.Name, Kind: kind, ID: id, Text: e.Text, Since: e.At})
	}
	for _, p := range th.f.perms {
		add(protocol.WaitPermission, p.ID, p)
	}
	if failed(th) {
		add(protocol.WaitFailed, failedID, *th.f.failure)
	}
	return out
}

// failedID names a session's failure in the waits list; a session has at
// most one.
const failedID = "failed"

// failed says the session's last turn failed and nothing came after it: while
// a turn runs or messages wait, the failure is behind it.
func failed(th *session) bool {
	return th.f.failure != nil && !th.t.Resolved && !th.canStop() && len(th.t.Queue) == 0
}

// Waits is what needs the person in every workspace, oldest first.
func (h *Server) Waits() []protocol.Wait {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waits()
}

func (h *Server) waits() []protocol.Wait {
	out := []protocol.Wait{}
	for _, ws := range h.workspaces {
		for _, th := range ws.sessions {
			if !th.deleted {
				out = append(out, waitsOf(ws, th)...)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.Wait) int {
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return strings.Compare(a.Workspace+"\x00"+a.Session+"\x00"+a.ID, b.Workspace+"\x00"+b.Session+"\x00"+b.ID)
	})
	return out
}

// publishWaits sends the waits list when it changed. Callers hold h.mu.
func (h *Server) publishWaits() {
	ws := h.waits()
	if slices.EqualFunc(ws, h.lastWaits, func(a, b protocol.Wait) bool {
		return a.Workspace == b.Workspace && a.Session == b.Session && a.Kind == b.Kind && a.ID == b.ID && a.Text == b.Text && a.Since.Equal(b.Since)
	}) {
		return
	}
	h.lastWaits = ws
	h.publish(protocol.Update{Kind: protocol.UpdateWaits, Waits: ws})
}

// Dismiss takes a failure off the waits list. A permission or a question is
// answered instead.
func (h *Server) Dismiss(workspaceName, name, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	switch {
	case id == failedID && failed(th):
	case slices.ContainsFunc(waitsOf(ws, th), func(w protocol.Wait) bool { return w.ID == id }):
		return errors.New("answer it instead: allow, deny, or skip")
	default:
		return fmt.Errorf("nothing waits as %q on %s", id, name)
	}
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalDismissed, ID: id})
	h.changed(ws, th)
	return nil
}
