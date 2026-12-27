package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/model"
)

func TestActionsAndSignalsPrintOneLineEach(t *testing.T) {
	var b strings.Builder
	listActions(&b, []model.Action{{Name: "review", Where: "hub", Title: "Review a PR", Args: map[string]string{"pr": "number", "note": "string?"}}})
	if got := b.String(); !strings.Contains(got, "review  server  note:string? pr:number  Review a PR") {
		t.Fatalf("actions:\n%s", got)
	}
	b.Reset()
	printSignal(&b, model.Signal{Name: model.SignalState, Project: "demo", Session: "api", Old: model.StateRunning, New: model.StateIdle}, false)
	printSignal(&b, model.Signal{Name: model.SignalState, Project: "demo", Session: "new", New: model.StateIdle}, false)
	printSignal(&b, model.Signal{Name: model.SignalWaiting, Project: "demo", Session: "api", Why: "a review"}, false)
	printSignal(&b, model.Signal{Name: model.SignalTurnDone, Project: "demo", Session: "api", Why: "done"}, true)
	want := "session.state  demo/api  running → idle\nsession.state  demo/new  new → idle\nsession.waiting  demo/api  a review\n" +
		`{"name":"turn.done","project":"demo","session":"api","why":"done"}` + "\n"
	if b.String() != want {
		t.Fatalf("signals:\n%s\nwant\n%s", b.String(), want)
	}
}

func TestDoFindsTheProjectThroughASymlink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	pin, _ := filepath.EvalSymlinks(real)
	ws := []model.WorkspaceView{{Name: "other", Pin: "/elsewhere"}, {Name: "demo", Pin: pin}}
	if got := projectOf(ws, link); got != "demo" {
		t.Fatalf("projectOf(%s) = %q, want demo", link, got)
	}
}
