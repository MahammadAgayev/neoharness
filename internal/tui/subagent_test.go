package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func subEvent(id, name, state, doing, summary string, tools int) protocol.Event {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := &protocol.Subagent{Name: name, State: state, Doing: doing, Summary: summary, Tools: tools, Started: at}
	if state != protocol.SubagentRunning {
		s.Ended = at.Add(2 * time.Minute)
	}
	return protocol.Event{Kind: protocol.EventSubagent, ID: id, Subagent: s}
}

func setMain(h *neoharness, state protocol.State, running ...string) {
	v := h.a.sessions["main"]
	v.State, v.Subagents = state, running
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
}

// TestSubagentsShowAsAGroupInTheChat: each subagent is one row, its own
// work stays out of the chat, and the group folds once all are done and
// you write again.
func TestSubagentsShowAsAGroupInTheChat(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	setMain(h, protocol.StateRunning, "a1")
	applyAll(h,
		protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "map the code"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		subEvent("a1", "read the queue", protocol.SubagentRunning, "Reading queue.go", "", 3),
		protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "r1", Parent: "a1", Detail: "queue.go"},
		protocol.Event{Kind: protocol.EventText, Parent: "a1", Text: "the queue is a slice"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a2", Detail: "read the client"},
		subEvent("a2", "read the client", protocol.SubagentDone, "", "The client retries twice.\nMore below.", 21),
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
	applyAll(h, subEvent("a1", "read the queue", protocol.SubagentDone, "", "The queue drops a message.", 7))
	if h.rowOf("read the client") != before || strings.Count(h.screen(), "\n") != rows {
		t.Fatal("a row that changed moved the rows under it")
	}
	h.see("▾ 2 subagents · 2 done")

	// Your next message folds a group that is done; za opens it again.
	applyAll(h, protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "thanks"})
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
	setMain(h, protocol.StateIdle)
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		subEvent("a1", "read the queue", protocol.SubagentRunning, "Reading queue.go", "", 3),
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
	setMain(h, protocol.StateRunning, "a2")
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a1", Detail: "old"},
		subEvent("a1", "old", protocol.SubagentRunning, "Reading old.go", "", 3),
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a2", Detail: "new"},
		subEvent("a2", "new", protocol.SubagentRunning, "Reading new.go", "", 1),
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
		if got := viewLabel(protocol.SessionView{State: protocol.StateBackground, Background: c.bg, Subagents: c.subs}); got != c.want {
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
	setMain(h, protocol.StateRunning, "a1")
	brief := subEvent("a1", "read the queue", protocol.SubagentRunning, "Reading queue.go", "", 1)
	brief.Subagent.Prompt = "Read server/queue.go.\nSay how it drops messages.\nBe short.\nNo edits.\nOne more line."
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a1", Detail: "read the queue"},
		brief,
		protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "r1", Parent: "a1", Detail: "server/queue.go"},
		protocol.Event{Kind: protocol.EventText, Parent: "a1", Text: "the queue is a slice"},
	)
	h.press("<Esc>", "gg", "/Reading queue", "<CR>", "<CR>")
	if b := h.a.cur.Buf; b.Kind != KindTool || !strings.Contains(b.Title, "read the queue") {
		t.Fatalf("<CR> on the row opened %v %q", b.Kind, b.Title)
	}
	h.a.draw()
	for _, want := range []string{"from main · brief ▸", "▸ 1 tool call", "the queue is a slice", "● running"} {
		h.see(want)
	}
	if strings.Contains(h.screen(), "Say how it drops") {
		t.Fatal("a long brief starts folded")
	}

	// Its new work shows while the view is open.
	applyAll(h,
		protocol.Event{Kind: protocol.EventText, Parent: "a1", Text: "it drops one on a stop"},
		subEvent("a1", "read the queue", protocol.SubagentDone, "", "it drops one on a stop", 2),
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
	v := h.a.sessions["main"]
	v.State = protocol.StateWaiting
	v.Permission = &protocol.Permission{ID: "p1", Tool: "Bash", Detail: "go test ./...", From: "run the tests"}
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("Bash · from run the tests")
}

// TestDiffTurnListsWhatASubagentChanged: the turn's changes include its
// subagents' edits, though the chat leaves their tool calls out.
func TestDiffTurnListsWhatASubagentChanged(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	h.srv.tools = map[string]protocol.ToolResult{
		"e1": {ID: "e1", File: "/p/notes.md", Hunks: []protocol.Hunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1, Lines: []string{"-two", "+TWO"}}}},
	}
	applyAll(h,
		protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "edit the notes"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Agent", ID: "a1", Detail: "edit notes"},
		subEvent("a1", "edit notes", protocol.SubagentRunning, "", "", 0),
		protocol.Event{Kind: protocol.EventTool, Tool: "Edit", ID: "e1", Parent: "a1", Detail: "/p/notes.md"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "e1", Parent: "a1", Added: 1, Removed: 1},
		subEvent("a1", "edit notes", protocol.SubagentDone, "", "done", 1),
	)
	h.press("i", "<Esc>", ":diff turn", "<CR>")
	h.a.draw()
	h.see("/p/notes.md")
	h.see("+TWO")
}
