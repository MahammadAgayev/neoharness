package scripting

import (
	"slices"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestSignalTrackerNamesWhatHappened(t *testing.T) {
	var tr Tracker
	tr.Seed("demo", []protocol.SessionView{{Name: "api", State: protocol.StateIdle}})
	names := func(u protocol.Update) []string {
		var out []string
		for _, s := range tr.Next(u) {
			out = append(out, s.Name)
		}
		return out
	}
	session := func(s protocol.State) protocol.Update {
		return protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", View: &protocol.SessionView{Name: "api", State: s, Waiting: "a review"}}
	}
	if got := names(session(protocol.StateIdle)); got != nil {
		t.Fatalf("a seeded state that did not change made %v", got)
	}
	if got := names(session(protocol.StateRunning)); !slices.Equal(got, []string{StateChanged}) {
		t.Fatalf("idle to running made %v", got)
	}
	if got := names(session(protocol.StateWaiting)); !slices.Equal(got, []string{StateChanged, TurnDone, Waiting}) {
		t.Fatalf("running to waiting made %v", got)
	}
	if got := tr.Next(session(protocol.StateWaiting)); got != nil {
		t.Fatalf("the same state again made %v", got)
	}
}

func TestAPermissionIsNotTheEndOfATurn(t *testing.T) {
	var tr Tracker
	tr.Seed("demo", []protocol.SessionView{{Name: "api", State: protocol.StateRunning}})
	names := func(s protocol.State, perm string) []string {
		v := &protocol.SessionView{Name: "api", State: s}
		if perm != "" {
			v.Permission = &protocol.Permission{ID: perm, Tool: "Bash"}
		}
		var out []string
		for _, x := range tr.Next(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", View: v}) {
			out = append(out, x.Name)
		}
		return out
	}
	if got := names(protocol.StateWaiting, "p1"); !slices.Equal(got, []string{StateChanged, Waiting}) {
		t.Fatalf("a permission in a turn made %v", got)
	}
	if got := names(protocol.StateWaiting, "p2"); !slices.Equal(got, []string{Waiting}) {
		t.Fatalf("the next permission made %v", got)
	}
	if got := names(protocol.StateRunning, ""); !slices.Equal(got, []string{StateChanged}) {
		t.Fatalf("back to running made %v", got)
	}
	if got := names(protocol.StateIdle, ""); !slices.Equal(got, []string{StateChanged, TurnDone}) {
		t.Fatalf("the end of the turn made %v", got)
	}
}
