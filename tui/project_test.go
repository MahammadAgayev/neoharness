package tui

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// startProject opens the project of a folder, as Run does.
func startProject(t *testing.T, f *fakeClient, dir string) *neoharness {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	s.SetSize(120, 36)
	h := &neoharness{t: t, a: newApp(s, f), s: s, hub: f}
	h.a.dir = dir
	h.a.openProject()
	h.a.draw()
	return h
}

func projectFake(now time.Time) *fakeClient {
	f := newFake()
	f.threads["demo"] = []model.ThreadView{
		{Workspace: "demo", Name: "main", Role: model.RoleThread, State: model.StateIdle, Since: now.Add(-time.Hour)},
		{Workspace: "demo", Name: "fix", Role: model.RoleThread, State: model.StateIdle, Since: now},
		{Workspace: "demo", Name: "done", Role: model.RoleThread, State: model.StateResolved, Since: now.Add(time.Hour)},
	}
	return f
}

func TestStartsInTheSessionThatMovedLast(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	if n := len(h.a.root.windows()); n != 1 || !h.a.focusedOn("fix") {
		t.Fatalf("%d windows on %s, want fix alone", n, h.a.cur.Buf.Name)
	}
	h.press(":open more", "<CR>")
	if n := len(h.a.root.windows()); n != 1 || !h.a.focusedOn("more") {
		t.Errorf("after :open, %d windows on %s, want more alone", n, h.a.cur.Buf.Name)
	}
}

func TestStartSkipsACoordinatorNobodyWroteTo(t *testing.T) {
	f := projectFake(time.Now())
	f.events = nil
	f.threads["demo"] = append(f.threads["demo"], model.ThreadView{Workspace: "demo", Name: model.Coordinator,
		Role: model.RoleCoordinator, State: model.StateIdle, Since: time.Now().Add(time.Minute)})
	if h := startProject(t, f, "/src/demo"); !h.a.focusedOn("fix") {
		t.Errorf("started on %s, want fix", h.a.cur.Buf.Name)
	}
}

func TestDeletedSessionFallsBackWithNoCoordinator(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	for _, n := range []string{"fix", "main", "done"} {
		h.a.apply(model.Update{Kind: model.UpdateDeleted, Workspace: "demo", Thread: n})
		h.a.draw()
		if h.a.focusedOn(n) || h.a.focusedOn(model.Coordinator) {
			t.Fatalf("after %s went, the window shows %s", n, h.a.cur.Buf.Name)
		}
	}
	h.press("<Space>c")
	h.see("no coordinator")
}

func TestProjectOpensWhenAnOlderHubHasRestarted(t *testing.T) {
	f := newFake()
	ws := f.workspaces
	f.workspaces = nil // OpenFolder fails, as on a hub that lacks it
	h := startProject(t, f, "/src/demo")
	if h.a.workspace != "" {
		t.Fatal("nothing should be open")
	}
	f.workspaces = ws
	h.a.handle(evResync{})
	if h.a.workspace != "demo" {
		t.Error("the project should open on the reconnect")
	}
}
