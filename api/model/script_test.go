package model

import (
	"slices"
	"testing"
)

func TestSignalTrackerNamesWhatHappened(t *testing.T) {
	var tr SignalTracker
	tr.Seed("demo", []ThreadView{{Name: "api", State: StateIdle}})
	names := func(u Update) []string {
		var out []string
		for _, s := range tr.Next(u) {
			out = append(out, s.Name)
		}
		return out
	}
	thread := func(s State) Update {
		return Update{Kind: UpdateThread, Workspace: "demo", View: &ThreadView{Name: "api", State: s, Waiting: "a review"}}
	}
	if got := names(thread(StateIdle)); got != nil {
		t.Fatalf("a seeded state that did not change made %v", got)
	}
	if got := names(thread(StateRunning)); !slices.Equal(got, []string{SignalState}) {
		t.Fatalf("idle to running made %v", got)
	}
	if got := names(thread(StateWaiting)); !slices.Equal(got, []string{SignalState, SignalTurnDone, SignalWaiting}) {
		t.Fatalf("running to waiting made %v", got)
	}
	if got := tr.Next(thread(StateWaiting)); got != nil {
		t.Fatalf("the same state again made %v", got)
	}
	art := tr.Next(Update{Kind: UpdateArtifact, Workspace: "demo", Artifact: &Artifact{Name: "plan", Thread: "api"}})
	if len(art) != 1 || art[0].Name != SignalArtifact || art[0].Artifact != "plan" || art[0].Session != "api" {
		t.Fatalf("artifact update made %+v", art)
	}
}
