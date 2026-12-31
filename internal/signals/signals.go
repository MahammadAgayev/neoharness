// Package signals turns shared session updates into named events for scripts.
package signals

import "github.com/MahammadAgayev/neoharness/internal/shared/protocol"

// Signal is a named thing that happened, for scripts: init.lua's
// neoharness.on and `neoharness events`. Server updates are many and low-level;
// a signal is one of a few names a person can hook.
type Signal struct {
	Name    string         `json:"name"`
	Project string         `json:"project"`
	Session string         `json:"session,omitempty"`
	Old     protocol.State `json:"old,omitempty"`
	New     protocol.State `json:"new,omitempty"`
	// Why is what a waiting session waits for.
	Why string `json:"why,omitempty"`
}

// The signal names.
const (
	StateChanged = "session.state"   // a session's state changed
	Waiting      = "session.waiting" // a session waits for the person
	TurnDone     = "turn.done"       // a turn ended: running became something else
)

// Names lists the signal names, for help and checks.
var Names = []string{StateChanged, Waiting, TurnDone}

// Tracker turns server updates into signals. It keeps each session's last
// view, as an update holds only the new one.
type Tracker struct {
	last map[string]seen
}

type seen struct {
	state protocol.State
	perm  string
}

func seenOf(v protocol.SessionView) seen {
	s := seen{state: v.State}
	if v.Permission != nil {
		s.perm = v.Permission.ID
	}
	return s
}

// inTurn says a turn runs: a permission shows as waiting, but the turn
// waits inside it.
func (s seen) inTurn() bool {
	return s.state == protocol.StateRunning || s.state == protocol.StateWaiting && s.perm != ""
}

// Seed tells the tracker the states sessions have now, so the first update
// of each does not look like a change.
func (t *Tracker) Seed(project string, vs []protocol.SessionView) {
	if t.last == nil {
		t.last = map[string]seen{}
	}
	for _, v := range vs {
		t.last[project+"/"+v.Name] = seenOf(v)
	}
}

// Next is the signals one update makes; most make none.
func (t *Tracker) Next(u protocol.Update) []Signal {
	if t.last == nil {
		t.last = map[string]seen{}
	}
	switch u.Kind {
	case protocol.UpdateDeleted:
		delete(t.last, u.Workspace+"/"+u.Session)
		return nil
	case protocol.UpdateSession:
	default:
		return nil
	}
	v := u.View
	if v == nil {
		return nil
	}
	key := u.Workspace + "/" + v.Name
	old, had := t.last[key]
	now := seenOf(*v)
	t.last[key] = now
	if had && old == now {
		return nil
	}
	base := Signal{Project: u.Workspace, Session: v.Name, Old: old.state, New: v.State}
	var out []Signal
	if !had || old.state != now.state {
		out = append(out, withName(base, StateChanged))
	}
	if old.inTurn() && !now.inTurn() {
		out = append(out, withName(base, TurnDone))
	}
	// A new permission waits anew, though the state stays waiting.
	if v.State == protocol.StateWaiting && (old.state != protocol.StateWaiting || old.perm != now.perm) {
		s := withName(base, Waiting)
		s.Why = v.Waiting
		if p := v.Permission; p != nil {
			s.Why = "permission · " + p.Tool + "  " + p.Detail
		}
		out = append(out, s)
	}
	return out
}

func withName(s Signal, name string) Signal {
	s.Name = name
	return s
}
