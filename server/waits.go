package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// waitsOf is what waits on the person in one session: what its journal
// opened and nothing closed since.
func waitsOf(ws *space, th *session) []model.Wait {
	var out []model.Wait
	add := func(kind model.WaitKind, id string, e model.JournalEntry) {
		out = append(out, model.Wait{Workspace: ws.p.Name, Session: th.t.Name, Kind: kind, ID: id, Text: e.Text, Since: e.At})
	}
	for _, p := range th.f.perms {
		add(model.WaitPermission, p.ID, p)
	}
	if failed(th) {
		add(model.WaitFailed, failedID, *th.f.failure)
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

// failure is why the session's last turn failed, while that is open.
func failure(th *session) string {
	if th.f.failure == nil {
		return ""
	}
	return th.f.failure.Text
}

// Waits is what needs the person in every workspace, oldest first.
func (h *Server) Waits() []model.Wait {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waits()
}

func (h *Server) waits() []model.Wait {
	out := []model.Wait{}
	for _, ws := range h.workspaces {
		for _, th := range ws.sessions {
			if !th.deleted {
				out = append(out, waitsOf(ws, th)...)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b model.Wait) int {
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
	if slices.EqualFunc(ws, h.lastWaits, func(a, b model.Wait) bool {
		return a.Workspace == b.Workspace && a.Session == b.Session && a.Kind == b.Kind && a.ID == b.ID && a.Text == b.Text && a.Since.Equal(b.Since)
	}) {
		return
	}
	h.lastWaits = ws
	h.publish(model.Update{Kind: model.UpdateWaits, Waits: ws})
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
	case slices.ContainsFunc(waitsOf(ws, th), func(w model.Wait) bool { return w.ID == id }):
		return errors.New("answer it instead: allow, deny, or skip")
	default:
		return fmt.Errorf("nothing waits as %q on %s", id, name)
	}
	h.note(ws, th, model.JournalEntry{Kind: model.JournalDismissed, ID: id})
	h.changed(ws, th)
	return nil
}
