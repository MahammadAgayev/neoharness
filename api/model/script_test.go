package model

import (
	"slices"
	"testing"
)

func TestSignalTrackerNamesWhatHappened(t *testing.T) {
	var tr SignalTracker
	tr.Seed("demo", []SessionView{{Name: "api", State: StateIdle}})
	names := func(u Update) []string {
		var out []string
		for _, s := range tr.Next(u) {
			out = append(out, s.Name)
		}
		return out
	}
	session := func(s State) Update {
		return Update{Kind: UpdateSession, Workspace: "demo", View: &SessionView{Name: "api", State: s, Waiting: "a review"}}
	}
	if got := names(session(StateIdle)); got != nil {
		t.Fatalf("a seeded state that did not change made %v", got)
	}
	if got := names(session(StateRunning)); !slices.Equal(got, []string{SignalState}) {
		t.Fatalf("idle to running made %v", got)
	}
	if got := names(session(StateWaiting)); !slices.Equal(got, []string{SignalState, SignalTurnDone, SignalWaiting}) {
		t.Fatalf("running to waiting made %v", got)
	}
	if got := tr.Next(session(StateWaiting)); got != nil {
		t.Fatalf("the same state again made %v", got)
	}
	art := tr.Next(Update{Kind: UpdateArtifact, Workspace: "demo", Artifact: &Artifact{Name: "plan", Session: "api"}})
	if len(art) != 1 || art[0].Name != SignalArtifact || art[0].Artifact != "plan" || art[0].Session != "api" {
		t.Fatalf("artifact update made %+v", art)
	}
}

func TestAPermissionIsNotTheEndOfATurn(t *testing.T) {
	var tr SignalTracker
	tr.Seed("demo", []SessionView{{Name: "api", State: StateRunning}})
	names := func(s State, perm string) []string {
		v := &SessionView{Name: "api", State: s}
		if perm != "" {
			v.Permission = &Permission{ID: perm, Tool: "Bash"}
		}
		var out []string
		for _, x := range tr.Next(Update{Kind: UpdateSession, Workspace: "demo", View: v}) {
			out = append(out, x.Name)
		}
		return out
	}
	if got := names(StateWaiting, "p1"); !slices.Equal(got, []string{SignalState, SignalWaiting}) {
		t.Fatalf("a permission in a turn made %v", got)
	}
	if got := names(StateWaiting, "p2"); !slices.Equal(got, []string{SignalWaiting}) {
		t.Fatalf("the next permission made %v", got)
	}
	if got := names(StateRunning, ""); !slices.Equal(got, []string{SignalState}) {
		t.Fatalf("back to running made %v", got)
	}
	if got := names(StateIdle, ""); !slices.Equal(got, []string{SignalState, SignalTurnDone}) {
		t.Fatalf("the end of the turn made %v", got)
	}
}
