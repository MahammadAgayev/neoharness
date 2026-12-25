package main

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestActionsAndSignalsPrintOneLineEach(t *testing.T) {
	var b strings.Builder
	listActions(&b, []model.Action{{Name: "review", Where: "hub", Title: "Review a PR", Args: map[string]string{"pr": "number", "note": "string?"}}})
	if got := b.String(); !strings.Contains(got, "review  hub    note:string? pr:number  Review a PR") {
		t.Fatalf("actions:\n%s", got)
	}
	b.Reset()
	printSignal(&b, model.Signal{Name: model.SignalState, Project: "demo", Session: "api", Old: model.StateRunning, New: model.StateIdle}, false)
	printSignal(&b, model.Signal{Name: model.SignalWaiting, Project: "demo", Session: "api", Why: "a review"}, false)
	printSignal(&b, model.Signal{Name: model.SignalArtifact, Project: "demo", Artifact: "plan"}, true)
	want := "session.state  demo/api  running → idle\nsession.waiting  demo/api  a review\n" +
		`{"name":"artifact.written","project":"demo","artifact":"plan"}` + "\n"
	if b.String() != want {
		t.Fatalf("signals:\n%s\nwant\n%s", b.String(), want)
	}
}
