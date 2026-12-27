package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/prompts"
)

// MaxWake is the furthest ahead a session can ask to be woken.
const MaxWake = 24 * time.Hour

// wakeFrom is the sender of a wake-up message.
const wakeFrom = "neoharness"

// wakeCheck is how often a wake-up timer looks at the wall clock. Go timers
// stop while macOS sleeps, so without it a wake-up comes as late as the
// computer slept, and its passed time stays on screen.
var wakeCheck = time.Minute

// wallClock is the time a wake-up is due by; tests move it.
var wallClock = time.Now

// WakeMe wakes a session after d with a message that holds note, so it comes
// back to work that outlives its turn: nothing else wakes it. A new call
// replaces the old one; 0 cancels it.
func (h *Server) WakeMe(workspaceName, name string, d time.Duration, note string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if d < 0 || d > MaxWake {
		return fmt.Errorf("a wake-up is at most %s ahead", MaxWake)
	}
	t := th.t
	t.WakeAt, t.WakeNote = time.Time{}, ""
	if d > 0 {
		t.WakeAt, t.WakeNote = wallClock().UTC().Add(d), strings.TrimSpace(note)
	}
	h.armWake(ws, th)
	h.changed(ws, th)
	return nil
}

// armWake sets the timer of a session's wake-up, or stops it when there is
// none. A wake-up whose time passed while the server was down fires at once.
func (h *Server) armWake(ws *space, th *session) {
	if th.wake != nil {
		th.wake.Stop()
		th.wake = nil
	}
	at, note := th.t.WakeAt, th.t.WakeNote
	if at.IsZero() {
		return
	}
	th.wake = time.AfterFunc(min(at.Sub(wallClock()), wakeCheck), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		t := th.t
		if h.ctx.Err() != nil || th.deleted || t.Resolved || !t.WakeAt.Equal(at) {
			return
		}
		if wallClock().Before(at) {
			h.armWake(ws, th)
			return
		}
		t.WakeAt, t.WakeNote, th.wake = time.Time{}, "", nil
		h.enqueue(ws, th, wakeFrom, prompts.Wake(note))
	})
}
