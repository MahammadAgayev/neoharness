package hub

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// waitsOf is what waits on the person in one thread: what its journal
// opened and nothing closed since.
func waitsOf(ws *space, th *thread) []model.Wait {
	var out []model.Wait
	add := func(kind model.WaitKind, id string, e model.JournalEntry) {
		out = append(out, model.Wait{Workspace: ws.p.Name, Thread: th.t.Name, Kind: kind, ID: id, Text: e.Text, Since: e.At})
	}
	for _, p := range th.f.perms {
		add(model.WaitPermission, p.ID, p)
	}
	if q := th.f.ask; q != nil {
		add(model.WaitQuestion, q.ID, *q)
	}
	if failed(th) {
		add(model.WaitFailed, failedID, *th.f.failure)
	}
	return out
}

// failedID names a thread's failure in the waits list; a thread has at
// most one.
const failedID = "failed"

// failed says the thread's last turn failed and nothing came after it: while
// a turn runs or messages wait, the failure is behind it.
func failed(th *thread) bool {
	return th.f.failure != nil && !th.t.Resolved && !th.busy && len(th.t.Queue) == 0
}

// failure is why the thread's last turn failed, while that is open.
func failure(th *thread) string {
	if th.f.failure == nil {
		return ""
	}
	return th.f.failure.Text
}

// Waits is what needs the person in every workspace, oldest first.
func (h *Hub) Waits() []model.Wait {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waits()
}

func (h *Hub) waits() []model.Wait {
	out := []model.Wait{}
	for _, ws := range h.workspaces {
		for _, th := range ws.threads {
			if !th.deleted {
				out = append(out, waitsOf(ws, th)...)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b model.Wait) int {
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return strings.Compare(a.Workspace+"\x00"+a.Thread+"\x00"+a.ID, b.Workspace+"\x00"+b.Thread+"\x00"+b.ID)
	})
	return out
}

// publishWaits sends the waits list when it changed. Callers hold h.mu.
func (h *Hub) publishWaits() {
	ws := h.waits()
	if slices.EqualFunc(ws, h.lastWaits, func(a, b model.Wait) bool {
		return a.Workspace == b.Workspace && a.Thread == b.Thread && a.Kind == b.Kind && a.ID == b.ID && a.Text == b.Text && a.Since.Equal(b.Since)
	}) {
		return
	}
	h.lastWaits = ws
	h.publish(model.Update{Kind: model.UpdateWaits, Waits: ws})
}

// Dismiss takes a failure off the waits list. A permission or a question is
// answered instead.
func (h *Hub) Dismiss(workspaceName, name, id string) error {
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
