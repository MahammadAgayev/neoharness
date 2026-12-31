package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

// startProject opens the project of a folder, as Run does.
func startProject(t *testing.T, f *fakeClient, dir string) *neoharness {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	s.SetSize(120, 36)
	h := &neoharness{t: t, a: newApp(tui.New(s), f), s: s, srv: f}
	h.a.dir = dir
	h.a.openProject()
	h.a.draw()
	return h
}

func projectFake(now time.Time) *fakeClient {
	f := newFake()
	f.sessions["demo"] = []protocol.SessionView{
		{Workspace: "demo", Name: "main", State: protocol.StateIdle, Since: now.Add(-time.Hour)},
		{Workspace: "demo", Name: "fix", State: protocol.StateIdle, Since: now},
		{Workspace: "demo", Name: "done", State: protocol.StateResolved, Since: now.Add(time.Hour)},
	}
	return f
}

func TestStartsInTheSessionThatMovedLast(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	if n := len(h.a.ed.Root.Windows()); n != 1 || !h.a.focusedOn("fix") {
		t.Fatalf("%d windows on %s, want fix alone", n, h.a.ed.Cur.Buf.Name)
	}
	h.press(":open more", "<CR>")
	if n := len(h.a.ed.Root.Windows()); n != 1 || !h.a.focusedOn("more") {
		t.Errorf("after :open, %d windows on %s, want more alone", n, h.a.ed.Cur.Buf.Name)
	}
}

func TestChatHistoryLoadsOnDemandAndMergesLiveEvents(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	f := projectFake(time.Now())
	h.a.srv.Client, h.srv = f, f
	var requests []func() evHistory
	h.a.readHistory = func(read func() evHistory) { requests = append(requests, read) }
	h.a.openProject()
	h.a.draw()
	if len(requests) != 1 || h.a.chat("main").Chat().Loading() {
		t.Fatalf("project open started %d history reads, want only fix", len(requests))
	}
	first := protocol.Event{Kind: protocol.EventText, Offset: 10, Text: "already in history"}
	second := protocol.Event{Kind: protocol.EventText, Offset: 20, Text: "included during read"}
	third := protocol.Event{Kind: protocol.EventText, Offset: 30, Text: "arrived after read"}
	f.events["fix"] = []protocol.Event{first, second}
	snapshot := requests[0]()
	apply := func(ev protocol.Event) {
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "fix", Event: &ev})
	}
	apply(second)
	apply(third)
	h.press("i", "my draft")
	h.a.handle(snapshot)
	apply(first)
	h.a.draw()
	b := h.a.chat("fix")
	if b.Chat().Blocks() != 3 || b.Chat().Source(0) != first.Text ||
		b.Chat().Source(1) != second.Text || b.Chat().Source(2) != third.Text {
		t.Fatalf("history and stream did not merge in order: %d blocks", b.Chat().Blocks())
	}
	h.see("my draft")
	h.press("<Esc>", ":b main", "<CR>")
	if len(requests) != 2 || !h.a.chat("main").Chat().Loading() {
		t.Fatalf("opening main did not start its own history read: %d requests", len(requests))
	}
}

func TestChatHistoryRetriesAfterReopeningAndDropsAnOldPreview(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.a.srv.Client = projectFake(time.Now())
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
	h.a.apply(protocol.Update{Kind: protocol.UpdateDelta, Workspace: "demo", Session: "fix", Text: "old preview"})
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
	f.events["main"] = []protocol.Event{{Kind: protocol.EventText, Text: "a unique transcript result"}}
	h.a.srv.Client = f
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

func TestDeletedSessionFallsBackToAnother(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	for _, n := range []string{"fix", "main", "done"} {
		h.a.apply(protocol.Update{Kind: protocol.UpdateDeleted, Workspace: "demo", Session: n})
		h.a.draw()
		if h.a.focusedOn(n) {
			t.Fatalf("after %s went, the window shows %s", n, h.a.ed.Cur.Buf.Name)
		}
	}
}

func TestProjectOpensOnTheReconnectWhenItFailedFirst(t *testing.T) {
	f := newFake()
	ws := f.workspaces
	f.workspaces = nil // OpenFolder fails
	h := startProject(t, f, "/src/demo")
	if h.a.srv.workspace != "" {
		t.Fatal("nothing should be open")
	}
	f.workspaces = ws
	h.a.handle(evResync{})
	if h.a.srv.workspace != "demo" {
		t.Error("the project should open on the reconnect")
	}
}

// Another project shares the server, and this TUI hears of it: nothing on
// screen may change.
func TestAnotherProjectChangesNothingOnScreen(t *testing.T) {
	h := startProject(t, projectFake(time.Now()), "/src/demo")
	h.press("<Space>s")
	before := h.screen()
	v := protocol.SessionView{Workspace: "ops", Name: "deploy", State: protocol.StateWaiting, Waiting: "which one?"}
	for _, u := range []protocol.Update{
		{Kind: protocol.UpdateWorkspace, Workspace: "ops", Summary: &protocol.WorkspaceView{Name: "ops", Counts: map[protocol.State]int{protocol.StateWaiting: 1}}},
		{Kind: protocol.UpdateSession, Workspace: "ops", Session: "deploy", View: &v},
		{Kind: protocol.UpdateEvent, Workspace: "ops", Session: "deploy", Event: &protocol.Event{Kind: protocol.EventError, Text: "it broke"}},
		{Kind: protocol.UpdateEvent, Workspace: "ops", Session: "main", Event: &protocol.Event{Kind: protocol.EventNote, Text: "look"}},
		{Kind: protocol.UpdateWaits, Waits: []protocol.Wait{{Workspace: "ops", Session: "deploy", Kind: protocol.WaitPermission, ID: "p", Text: "Bash: make deploy"}}},
		{Kind: protocol.UpdateDeleted, Workspace: "ops", Session: "fix"},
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
	h.a.apply(protocol.Update{Kind: protocol.UpdateWorkspace, Workspace: "ops", Summary: &protocol.WorkspaceView{Name: "ops", Live: 1}})
	if n := h.a.srv.running(); n != 2 {
		t.Errorf("running = %d, want the turn here and the other project's: they share the server", n)
	}
}

// The first start of a server with path names renames the projects under an
// open TUI: it stays in its project, with the draft.
func TestAnOpenProjectFollowsItsNewName(t *testing.T) {
	f := projectFake(time.Now())
	h := startProject(t, f, "/src/demo")
	h.press("i", "my draft")
	f.sessions["-src-demo"] = f.sessions["demo"]
	delete(f.sessions, "demo")
	f.workspaces = slices.Clone(f.workspaces)
	f.workspaces[0].Name, f.workspaces[0].Label = "-src-demo", "demo"
	h.a.resync()
	h.a.draw()
	if h.a.srv.workspace != "-src-demo" || h.a.ed.Cur.Buf != h.a.chat("fix") {
		t.Fatalf("in %q on %s", h.a.srv.workspace, h.a.ed.Cur.Buf.Name)
	}
	h.see("my draft")
	if s := h.screen(); strings.Contains(s, "-src-demo") {
		t.Errorf("the screen shows the id:\n%s", s)
	}
	h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "-src-demo", Session: "fix", Event: &protocol.Event{Kind: protocol.EventText, Text: "still here"}})
	h.a.draw()
	h.see("still here")
}
