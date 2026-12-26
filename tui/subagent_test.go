package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func subEvent(id, name, state, doing, summary string, tools int) model.Event {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := &model.Subagent{Name: name, State: state, Doing: doing, Summary: summary, Tools: tools, Started: at}
	if state != model.SubagentRunning {
		s.Ended = at.Add(2 * time.Minute)
	}
	return model.Event{Kind: model.EventSubagent, ID: id, Subagent: s}
}

func setCoordinator(h *neoharness, state model.State, running ...string) {
	v := h.a.sessions[model.Coordinator]
	v.State, v.Subagents = state, running
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
}

// TestSubagentsShowAsAGroupInTheChat: each subagent is one row, its own
// work stays out of the chat, and the group folds once all are done and
// you write again.
func TestSubagentsShowAsAGroupInTheChat(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	setCoordinator(h, model.StateRunning, "a1")
	applyAll(h,
		model.Event{Kind: model.EventMessage, From: model.User, Text: "map the code"},
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		subEvent("a1", "read the queue", model.SubagentRunning, "Reading queue.go", "", 3),
		model.Event{Kind: model.EventTool, Tool: "Read", ID: "r1", Parent: "a1", Detail: "queue.go"},
		model.Event{Kind: model.EventText, Parent: "a1", Text: "the queue is a slice"},
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a2", Detail: "read the client"},
		subEvent("a2", "read the client", model.SubagentDone, "", "The client retries twice.\nMore below.", 21),
	)
	h.see("▾ 2 subagents · 1 running · 1 done")
	for _, want := range []string{"read the queue", "Reading queue.go", "3 tools", "The client retries twice.", "21 tools · 2m"} {
		h.see(want)
	}
	if s := h.screen(); strings.Contains(s, "the queue is a slice") || strings.Contains(s, "More below") {
		t.Fatalf("a subagent's own work shows in the chat:\n%s", s)
	}
	if strings.Contains(h.screen(), "Read  queue.go") {
		t.Fatal("a subagent's tool call is in the session's fold")
	}

	// Rows change in place: the group keeps its height.
	rows := strings.Count(h.screen(), "\n")
	before := h.rowOf("read the client")
	applyAll(h, subEvent("a1", "read the queue", model.SubagentDone, "", "The queue drops a message.", 7))
	if h.rowOf("read the client") != before || strings.Count(h.screen(), "\n") != rows {
		t.Fatal("a row that changed moved the rows under it")
	}
	h.see("▾ 2 subagents · 2 done")

	// Your next message folds a group that is done; za opens it again.
	applyAll(h, model.Event{Kind: model.EventMessage, From: model.User, Text: "thanks"})
	h.see("▸ 2 subagents · 2 done")
	if strings.Contains(h.screen(), "The queue drops a message.") {
		t.Fatal("the group should fold at your next message")
	}
	h.press("<Esc>", "gg")
	h.press("/2 subagents", "<CR>", "za")
	h.see("The queue drops a message.")
}

// TestASubagentLeftRunningEndsWithItsSession: a subagent the server does not
// list as running is not shown running, even one that never said it ended.
func TestASubagentLeftRunningEndsWithItsSession(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	setCoordinator(h, model.StateIdle)
	applyAll(h,
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		subEvent("a1", "read the queue", model.SubagentRunning, "Reading queue.go", "", 3),
	)
	h.see("ended with its session")
	h.see("▾ 1 subagent · 1 ended")
	if strings.Contains(h.screen(), "Reading queue.go") || strings.Contains(h.screen(), "· 1 running") {
		t.Fatalf("a subagent of a session that ended shows as running:\n%s", h.screen())
	}
}

// TestOnlyTheSubagentsTheServerRunsShowRunning: a new turn runs, and a
// subagent of an earlier turn that never said it ended stays ended.
func TestOnlyTheSubagentsTheServerRunsShowRunning(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	setCoordinator(h, model.StateRunning, "a2")
	applyAll(h,
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a1", Detail: "old"},
		subEvent("a1", "old", model.SubagentRunning, "Reading old.go", "", 3),
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a2", Detail: "new"},
		subEvent("a2", "new", model.SubagentRunning, "Reading new.go", "", 1),
	)
	h.see("▾ 2 subagents · 1 running · 1 ended")
	h.see("Reading new.go")
	if strings.Contains(h.screen(), "Reading old.go") {
		t.Fatalf("the old subagent shows as running:\n%s", h.screen())
	}
}

func TestBackgroundSubagentsAreNamed(t *testing.T) {
	for _, c := range []struct {
		bg   int
		subs []string
		want string
	}{{2, []string{"a", "b"}, "2 subagents"}, {1, []string{"a"}, "1 subagent"}, {3, []string{"a"}, "3 in background"}, {2, nil, "2 in background"}} {
		if got := viewLabel(model.SessionView{State: model.StateBackground, Background: c.bg, Subagents: c.subs}); got != c.want {
			t.Errorf("%d in background, subagents %v: %q, want %q", c.bg, c.subs, got, c.want)
		}
	}
}

// TestEnterOnASubagentOpensItsWork: its brief, its tool calls and its text,
// read-only, and <C-o> goes back to the chat.
func TestEnterOnASubagentOpensItsWork(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	setCoordinator(h, model.StateRunning, "a1")
	brief := subEvent("a1", "read the queue", model.SubagentRunning, "Reading queue.go", "", 1)
	brief.Subagent.Prompt = "Read server/queue.go.\nSay how it drops messages.\nBe short.\nNo edits.\nOne more line."
	applyAll(h,
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		brief,
		model.Event{Kind: model.EventTool, Tool: "Read", ID: "r1", Parent: "a1", Detail: "server/queue.go"},
		model.Event{Kind: model.EventText, Parent: "a1", Text: "the queue is a slice"},
	)
	h.press("<Esc>", "gg", "/Reading queue", "<CR>", "<CR>")
	if b := h.a.cur.Buf; b.Kind != KindTool || !strings.Contains(b.Title, "read the queue") {
		t.Fatalf("<CR> on the row opened %v %q", b.Kind, b.Title)
	}
	h.a.draw()
	for _, want := range []string{"from coordinator · brief ▸", "▸ 1 tool call", "the queue is a slice", "● running"} {
		h.see(want)
	}
	if strings.Contains(h.screen(), "Say how it drops") {
		t.Fatal("a long brief starts folded")
	}

	// Its new work shows while the view is open.
	applyAll(h,
		model.Event{Kind: model.EventText, Parent: "a1", Text: "it drops one on a stop"},
		subEvent("a1", "read the queue", model.SubagentDone, "", "it drops one on a stop", 2),
	)
	h.see("it drops one on a stop")
	h.see("✓ done")
	if n := strings.Count(h.screen(), "it drops one on a stop"); n != 1 {
		t.Errorf("the report shows %d times, want once", n)
	}

	h.press("<C-o>")
	if h.a.cur.Buf.Kind != KindChat {
		t.Fatalf("<C-o> went to %v", h.a.cur.Buf.Kind)
	}
}

func TestThePermissionCardNamesTheSubagent(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	v := h.a.sessions[model.Coordinator]
	v.State = model.StateWaiting
	v.Permission = &model.Permission{ID: "p1", Tool: "Bash", Detail: "go test ./...", From: "run the tests"}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("Bash · from run the tests")
}

// TestDiffTurnListsWhatASubagentChanged: the turn's changes include its
// subagents' edits, though the chat leaves their tool calls out.
func TestDiffTurnListsWhatASubagentChanged(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	h.srv.tools = map[string]model.ToolResult{
		"e1": {ID: "e1", File: "/p/notes.md", Hunks: []model.Hunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1, Lines: []string{"-two", "+TWO"}}}},
	}
	applyAll(h,
		model.Event{Kind: model.EventMessage, From: model.User, Text: "edit the notes"},
		model.Event{Kind: model.EventTool, Tool: "Agent", ID: "a1", Detail: "edit notes"},
		subEvent("a1", "edit notes", model.SubagentRunning, "", "", 0),
		model.Event{Kind: model.EventTool, Tool: "Edit", ID: "e1", Parent: "a1", Detail: "/p/notes.md"},
		model.Event{Kind: model.EventToolDone, ID: "e1", Parent: "a1", Added: 1, Removed: 1},
		subEvent("a1", "edit notes", model.SubagentDone, "", "done", 1),
	)
	h.press("i", "<Esc>", ":diff turn", "<CR>")
	h.a.draw()
	h.see("/p/notes.md")
	h.see("+TWO")
}
