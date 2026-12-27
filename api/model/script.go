package model

import (
	"fmt"
	"strconv"
	"strings"
)

// Signal is a named thing that happened, for scripts: init.lua's
// neoharness.on and `neoharness events`. Server updates are many and low-level;
// a signal is one of a few names a person can hook.
type Signal struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	Session string `json:"session,omitempty"`
	Old     State  `json:"old,omitempty"`
	New     State  `json:"new,omitempty"`
	// Why is what a waiting session waits for.
	Why      string `json:"why,omitempty"`
	Artifact string `json:"artifact,omitempty"`
}

// The signal names.
const (
	SignalState    = "session.state"   // a session's state changed
	SignalWaiting  = "session.waiting" // a session waits for the person
	SignalTurnDone = "turn.done"       // a turn ended: running became something else
	SignalArtifact = "artifact.written"
)

// Signals lists the signal names, for help and checks.
var Signals = []string{SignalState, SignalWaiting, SignalTurnDone, SignalArtifact}

// SignalTracker turns server updates into signals. It keeps each session's last
// view, as an update holds only the new one.
type SignalTracker struct {
	last map[string]seen
}

type seen struct {
	state State
	perm  string
}

func seenOf(v SessionView) seen {
	s := seen{state: v.State}
	if v.Permission != nil {
		s.perm = v.Permission.ID
	}
	return s
}

// inTurn says a turn runs: a permission shows as waiting, but the turn
// waits inside it.
func (s seen) inTurn() bool {
	return s.state == StateRunning || s.state == StateWaiting && s.perm != ""
}

// Seed tells the tracker the states sessions have now, so the first update
// of each does not look like a change.
func (t *SignalTracker) Seed(project string, vs []SessionView) {
	if t.last == nil {
		t.last = map[string]seen{}
	}
	for _, v := range vs {
		t.last[project+"/"+v.Name] = seenOf(v)
	}
}

// Next is the signals one update makes; most make none.
func (t *SignalTracker) Next(u Update) []Signal {
	if t.last == nil {
		t.last = map[string]seen{}
	}
	switch u.Kind {
	case UpdateArtifact:
		if u.Artifact == nil {
			return nil
		}
		return []Signal{{Name: SignalArtifact, Project: u.Workspace, Session: u.Artifact.Session, Artifact: u.Artifact.Name}}
	case UpdateDeleted:
		delete(t.last, u.Workspace+"/"+u.Session)
		return nil
	case UpdateSession:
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
		out = append(out, withName(base, SignalState))
	}
	if old.inTurn() && !now.inTurn() {
		out = append(out, withName(base, SignalTurnDone))
	}
	// A new permission waits anew, though the state stays waiting.
	if v.State == StateWaiting && (old.state != StateWaiting || old.perm != now.perm) {
		s := withName(base, SignalWaiting)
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

// Action is a thing a key, :do, `neoharness do` or a script can run. Args
// names each argument's type: string, number or boolean, with ? when it may
// be left out. Where is "hub" (the server, by its old name on the wire), or "tui" for one that runs in the TUI that
// calls it.
type Action struct {
	Name   string            `json:"name"`
	Title  string            `json:"title,omitempty"`
	Args   map[string]string `json:"args,omitempty"`
	Where  string            `json:"where"`
	Plugin string            `json:"plugin,omitempty"`
}

// UIActions are the built-in actions that run in the TUI that calls them.
// The server lists them; the TUI runs exactly these, and a test holds the two
// to this one list.
var UIActions = []Action{
	{Name: "ui.sessions", Title: "the sessions pane", Where: "tui"},
	{Name: "ui.sessions_all", Title: "every project and its sessions", Where: "tui"},
	{Name: "ui.pick_session", Title: "pick an open session", Where: "tui"},
	{Name: "ui.waits", Title: "what waits for you", Where: "tui"},
	{Name: "ui.grep", Title: "search every transcript", Where: "tui"},
	{Name: "ui.coordinator", Title: "go to the coordinator", Where: "tui"},
	{Name: "ui.yank", Title: "copy the line or selection to the system clipboard", Where: "tui"},
	{Name: "ui.notify", Title: "say text on the command line", Args: map[string]string{"text": "string"}, Where: "tui"},
	{Name: "ui.diff", Title: "the changes in the folder, as :diff", Where: "tui"},
	{Name: "ui.stack", Title: "pick a branch or pull request of the stack", Where: "tui"},
	{Name: "ui.stack_next", Title: "the next branch or pull request up the stack", Where: "tui"},
	{Name: "ui.stack_prev", Title: "the one down the stack", Where: "tui"},
	{Name: "ui.stage", Title: "stage the file, hunk or lines under the cursor", Where: "tui"},
	{Name: "ui.unstage", Title: "unstage the file, hunk or lines under the cursor", Where: "tui"},
	{Name: "ui.toggle_stage", Title: "stage or unstage what is under the cursor", Where: "tui"},
	{Name: "ui.discard", Title: "discard the change under the cursor", Where: "tui"},
	{Name: "ui.toggle_diff", Title: "show or hide a file's diff", Where: "tui"},
	{Name: "ui.open_diff", Title: "show a file's diff", Where: "tui"},
	{Name: "ui.close_diff", Title: "hide a file's diff", Where: "tui"},
	{Name: "ui.note", Title: "a review note on the line or selection", Where: "tui"},
	{Name: "ui.toggle_widget", Title: "open or close a plugin's fold above the prompt", Args: map[string]string{"plugin": "string"}, Where: "tui"},
	{Name: "ui.commit", Title: "commit what is staged", Args: map[string]string{"amend": "boolean?"}, Where: "tui"},
}

// ParseArgs reads KEY=VALUE words, as `neoharness do` and :do take them,
// typed by the action's Args.
func ParseArgs(words []string, types map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok {
			return nil, fmt.Errorf("%q is not KEY=VALUE", w)
		}
		switch strings.TrimSuffix(types[k], "?") {
		case "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("%s is a number, not %q", k, v)
			}
			out[k] = n
		case "boolean":
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, fmt.Errorf("%s is true or false, not %q", k, v)
			}
			out[k] = b
		default:
			out[k] = v
		}
	}
	return out, nil
}

// CheckArgs says which argument an action needs and did not get.
func CheckArgs(name string, types map[string]string, args map[string]any) error {
	for k, t := range types {
		if _, ok := args[k]; !ok && !strings.HasSuffix(t, "?") {
			return fmt.Errorf("%s needs %s", name, k)
		}
	}
	return nil
}
