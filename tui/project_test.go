package tui

import (
	"errors"
	"slices"
	"strings"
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
	h := &neoharness{t: t, a: newApp(s, f), s: s, srv: f}
	h.a.dir = dir
	h.a.openProject()
	h.a.draw()
	return h
}

func projectFake(now time.Time) *fakeClient {
	f := newFake()
	f.sessions["demo"] = []model.SessionView{
		{Workspace: "demo", Name: "main", Role: model.RoleSession, State: model.StateIdle, Since: now.Add(-time.Hour)},
		{Workspace: "demo", Name: "fix", Role: model.RoleSession, State: model.StateIdle, Since: now},
		{Workspace: "demo", Name: "done", Role: model.RoleSession, State: model.StateResolved, Since: now.Add(time.Hour)},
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
	f.sessions["demo"] = append(f.sessions["demo"], model.SessionView{Workspace: "demo", Name: model.Coordinator,
		Role: model.RoleCoordinator, State: model.StateIdle, Empty: true, Since: time.Now().Add(time.Minute)})
	if h := startProject(t, f, "/src/demo"); !h.a.focusedOn("fix") {
		t.Errorf("started on %s, want fix", h.a.cur.Buf.Name)
	}
}

func TestChatHistoryLoadsOnDemandAndMergesLiveEvents(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	f := projectFake(time.Now())
	h.a.c, h.srv = f, f
	var requests []func() evHistory
	h.a.readHistory = func(read func() evHistory) { requests = append(requests, read) }
	h.a.openProject()
	h.a.draw()
	if len(requests) != 1 || h.a.chat("main").history.request != nil {
		t.Fatalf("project open started %d history reads, want only fix", len(requests))
	}
	first := model.Event{Kind: model.EventText, Offset: 10, Text: "already in history"}
	second := model.Event{Kind: model.EventText, Offset: 20, Text: "included during read"}
	third := model.Event{Kind: model.EventText, Offset: 30, Text: "arrived after read"}
	f.events["fix"] = []model.Event{first, second}
	snapshot := requests[0]()
	apply := func(ev model.Event) {
		h.a.apply(model.Update{Kind: model.UpdateEvent, Workspace: "demo", Session: "fix", Event: &ev})
	}
	apply(second)
	apply(third)
	h.press("i", "my draft")
	h.a.handle(snapshot)
	apply(first)
	h.a.draw()
	b := h.a.chat("fix")
	if len(b.blocks) != 3 || b.blocks[0].text != first.Text ||
		b.blocks[1].text != second.Text || b.blocks[2].text != third.Text {
		t.Fatalf("history and stream did not merge in order: %d blocks", len(b.blocks))
	}
	h.see("my draft")
	h.press("<Esc>", ":b main", "<CR>")
	if len(requests) != 2 || h.a.chat("main").history.request == nil {
		t.Fatalf("opening main did not start its own history read: %d requests", len(requests))
	}
}

func TestChatHistoryRetriesAfterReopeningAndDropsAnOldPreview(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.a.c = projectFake(time.Now())
	var requests []func() evHistory
	h.a.readHistory = func(read func() evHistory) { requests = append(requests, read) }
	h.a.openProject()
	h.a.draw()
	failed := requests[0]()
	failed.err = errors.New("history read failed")
	h.a.handle(failed)
	h.a.draw()
	if len(requests) != 1 {
		t.Fatal("retrying on each frame would flood the server")
	}
	h.press(":b main", "<CR>", ":b fix", "<CR>")
	if len(requests) != 3 {
		t.Fatalf("got %d reads, want a new read after reopening fix", len(requests))
	}
	h.a.handle(requests[2]())
	h.a.apply(model.Update{Kind: model.UpdateDelta, Workspace: "demo", Session: "fix", Text: "old preview"})
	h.a.draw()
	h.see("old preview")
	h.a.resync()
	h.a.draw()
	if strings.Contains(h.screen(), "old preview") {
		t.Fatal("a reconnect kept a preview from the old stream")
	}
}

func TestTranscriptSearchShowsAnUnopenedChatWhenItsHistoryArrives(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	f := projectFake(time.Now())
	f.events["main"] = []model.Event{{Kind: model.EventText, Text: "a unique transcript result"}}
	h.a.c = f
	var requests []func() evHistory
	h.a.readHistory = func(read func() evHistory) { requests = append(requests, read) }
	h.a.openProject()
	h.a.draw()
	h.a.handle(requests[0]())
	h.press("<Space>pg", "unique")
	if len(requests) != 2 || len(h.a.picker.items) != 0 {
		t.Fatal("search should wait for the unopened chat in the background")
	}
	h.a.handle(requests[1]())
	h.a.draw()
	h.see("a unique transcript result")
	h.press("<CR>")
	if !h.a.focusedOn("main") {
		t.Fatal("the search result did not open its chat")
	}
}

func TestDeletedSessionFallsBackWithNoCoordinator(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	for _, n := range []string{"fix", "main", "done"} {
		h.a.apply(model.Update{Kind: model.UpdateDeleted, Workspace: "demo", Session: n})
		h.a.draw()
		if h.a.focusedOn(n) || h.a.focusedOn(model.Coordinator) {
			t.Fatalf("after %s went, the window shows %s", n, h.a.cur.Buf.Name)
		}
	}
}

func TestProjectOpensWhenAnOlderHubHasRestarted(t *testing.T) {
	f := newFake()
	ws := f.workspaces
	f.workspaces = nil // OpenFolder fails, as on a server that lacks it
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

// Another project shares the server, and this TUI hears of it: nothing on
// screen may change.
func TestAnotherProjectChangesNothingOnScreen(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	h.press("<Space>s")
	before := h.screen()
	v := model.SessionView{Workspace: "ops", Name: "deploy", Role: model.RoleSession, State: model.StateWaiting, Waiting: "which one?"}
	for _, u := range []model.Update{
		{Kind: model.UpdateWorkspace, Workspace: "ops", Summary: &model.WorkspaceView{Name: "ops", Counts: map[model.State]int{model.StateWaiting: 1}}},
		{Kind: model.UpdateSession, Workspace: "ops", Session: "deploy", View: &v},
		{Kind: model.UpdateEvent, Workspace: "ops", Session: "deploy", Event: &model.Event{Kind: model.EventError, Text: "it broke"}},
		{Kind: model.UpdateEvent, Workspace: "ops", Session: model.Coordinator, Event: &model.Event{Kind: model.EventNotice, Text: "look", NeedsYou: true}},
		{Kind: model.UpdateWaits, Waits: []model.Wait{{Workspace: "ops", Session: "deploy", Kind: model.WaitPermission, ID: "p", Text: "Bash: make deploy"}}},
		{Kind: model.UpdateDeleted, Workspace: "ops", Session: "fix"},
	} {
		h.a.apply(u)
		h.a.draw()
		if got := h.screen(); got != before {
			t.Fatalf("a %s update of another project changed the screen:\n%s", u.Kind, got)
		}
	}
	h.press("]q")
	h.see("nothing waits for you")
}

func TestAnotherProjectsTurnHoldsTheRestart(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	h.a.apply(model.Update{Kind: model.UpdateWorkspace, Workspace: "ops", Summary: &model.WorkspaceView{Name: "ops", Counts: map[model.State]int{model.StateRunning: 1}}})
	if n := h.a.running(); n != 2 {
		t.Errorf("running = %d, want the turn here and the other project's: they share the server", n)
	}
}

// A project has no coordinator until you ask for one.
func TestTheCoordinatorIsMadeWhenYouAskForIt(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	for range 2 {
		h.press(":coordinator", "<CR>", "<Esc>")
		if h.a.cur.Buf.Session != model.Coordinator {
			t.Fatalf(":coordinator shows %q", h.a.cur.Buf.Name)
		}
	}
	if !slices.Equal(h.srv.opened, []string{model.Coordinator}) {
		t.Fatalf("made %q, want one", h.srv.opened)
	}
}
