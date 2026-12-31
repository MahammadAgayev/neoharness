package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestActionsAndSignalsPrintOneLineEach(t *testing.T) {
	var b strings.Builder
	listActions(&b, []protocol.Action{{Name: "review", Where: "server", Title: "Review a PR", Args: map[string]string{"pr": "number", "note": "string?"}}})
	if got := b.String(); !strings.Contains(got, "review  server  note:string? pr:number  Review a PR") {
		t.Fatalf("actions:\n%s", got)
	}
	b.Reset()
	printSignal(&b, scripting.Signal{Name: scripting.StateChanged, Project: "demo", Session: "api", Old: protocol.StateRunning, New: protocol.StateIdle}, "work/demo", false)
	printSignal(&b, scripting.Signal{Name: scripting.StateChanged, Project: "demo", Session: "new", New: protocol.StateIdle}, "work/demo", false)
	printSignal(&b, scripting.Signal{Name: scripting.Waiting, Project: "demo", Session: "api", Why: "a review"}, "work/demo", false)
	printSignal(&b, scripting.Signal{Name: scripting.TurnDone, Project: "demo", Session: "api", Why: "done"}, "work/demo", true)
	want := "session.state  work/demo/api  running → idle\nsession.state  work/demo/new  new → idle\nsession.waiting  work/demo/api  a review\n" +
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
	ws := []protocol.WorkspaceView{{Name: "other", Pin: "/elsewhere"}, {Name: "demo", Pin: pin}}
	if got := projectOf(ws, link); got != "demo" {
		t.Fatalf("projectOf(%s) = %q, want demo", link, got)
	}
}
