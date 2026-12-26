package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
)

type testTaskSummary string

func (s testTaskSummary) spans(_ int, _, _ string, th *Theme) []Span {
	return []Span{{string(s), th.Fg}}
}

func TestRegisteredTaskSummaryRendersInTheDockAndSessionList(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	const label = "registered status"
	h.a.taskSummary = func(v model.SessionView) taskSummary {
		if v.Name == "api-tests" {
			return testTaskSummary(label)
		}
		return nil
	}
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	found := false
	for _, row := range h.a.cur.Buf.Lines(80, h.a.th, 0) {
		found = found || row.Dock && strings.Contains(row.Text(), label)
	}
	if !found {
		t.Fatal("registered status did not reach the prompt dock")
	}
	for _, row := range h.a.sessionsBuf.Lines(80, h.a.th, 0) {
		if strings.Contains(row.Text(), label) {
			return
		}
	}
	t.Fatal("registered status did not reach the sessions list")
}

func TestProgressWorksWithOrWithoutTodosAndHoldsStillWhileTyping(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	v := h.a.sessions["api-tests"]
	v.State = model.StateRunning
	v.Todos = nil
	v.Progress = &model.Progress{Percent: 40, Left: "write the test"}
	update := func() {
		h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
		h.a.draw()
	}
	update()
	h.see("▰▰▰▱▱▱▱ ~40% · write the test")
	if b := h.a.cur.Buf; b.ToggleTodo() {
		t.Fatal("progress without todos must not open a fold")
	}
	h.press("i", "draft")
	v.Progress = &model.Progress{Percent: 70, Left: "run the test"}
	update()
	h.see("~40%")
	if strings.Contains(h.screen(), "~70%") {
		t.Fatal("progress changed while typing")
	}
	h.press("<Esc>")
	h.see("~70% · run the test")

	v.Todos = []model.Todo{{Text: "edit", State: model.TodoDone}, {Text: "test", State: model.TodoActive}}
	update()
	h.see("~70% · 1 of 2 · run the test")
	b := h.a.cur.Buf
	if lines := b.dock.todoLines(16, h.a.th); len(lines) != 1 || width(lines[0].Text()) > 14 {
		t.Fatalf("progress wraps or overflows a narrow pane: %v", lines)
	}

	v.State, v.Progress = model.StateIdle, nil
	update()
	h.see("1 of 2 · test")
	if strings.Contains(h.screen(), "~70%") {
		t.Fatal("progress stayed on screen after the turn ended")
	}
	for _, row := range h.a.sessionsBuf.Lines(80, h.a.th, 0) {
		if strings.Contains(row.Text(), "~70%") {
			t.Fatal("progress stayed in the sessions list after the turn ended")
		}
	}
}

func TestProgressCommandCompletesAndAsks(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b api-tests", "<CR>", ":prog", "<Tab>")
	if got := string(h.a.cmd.text); got != "progress" {
		t.Fatalf("completed to %q", got)
	}
	h.press("<CR>")
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(h.a.notice, "~40%") && time.Now().Before(deadline) {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		time.Sleep(time.Millisecond)
	}
	h.a.draw()
	h.see("api-tests · ~40% · write the test")
}

func TestTodoShowsTheSessionsTodoListAndFollowsIt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b auth-refactor", "<CR>")
	chat := h.a.cur.Buf
	h.press(":todo", "<CR>")
	if b := h.a.cur.Buf; b.Kind != KindTodo || b.Session != "auth-refactor" {
		t.Fatalf("buffer %v %q", b.Kind, b.Session)
	}
	h.see("no todo list yet")

	v := h.a.sessions["auth-refactor"]
	v.Todos = []model.Todo{
		{ID: "1", Text: "Split the session store", State: model.TodoDone},
		{ID: "2", Text: "Move the tests", State: model.TodoActive},
		{ID: "3", Text: "Update the docs", State: model.TodoPending},
	}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	for _, want := range []string{"✓ Split the session store", "● Move the tests", "○ Update the docs", "1 of 3 done"} {
		h.see(want)
	}
	if muted, _, _ := h.a.th.Fg3.Decompose(); h.fgAt("Split the session store") != muted {
		t.Error("a done item is muted")
	}
	if !h.struck("Split the session store") {
		t.Error("a done item is struck through")
	}

	h.press("<C-o>")
	if h.a.cur.Buf != chat {
		t.Fatalf("<C-o> goes back to the chat, not %q", h.a.cur.Buf.Name)
	}
}

func TestTodoOutsideASessionNamesTheCoordinator(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":todo", "<CR>")
	if b := h.a.cur.Buf; b.Kind != KindTodo || b.Session != model.Coordinator {
		t.Fatalf("buffer %v %q", b.Kind, b.Session)
	}
	h.press(":todo api-tests", "<CR>")
	if b := h.a.cur.Buf; b.Session != "api-tests" {
		t.Fatalf(":todo with a name shows that session's list, not %q", b.Session)
	}
	h.press(":todo nobody", "<CR>")
	if !strings.Contains(h.screen(), "no session nobody") {
		t.Fatal("an unknown session is an error")
	}
}

func TestTodoLineShowsAboveThePromptAndUnfolds(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b auth-refactor", "<CR>")
	v := h.a.sessions["auth-refactor"]
	v.Todos = []model.Todo{
		{ID: "1", Text: "Split the session store", State: model.TodoDone},
		{ID: "2", Text: "Move the tests", State: model.TodoActive},
		{ID: "3", Text: "Update the docs", State: model.TodoPending},
	}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("▸ 1 of 3 · Move the tests")
	if strings.Contains(h.screen(), "Update the docs") {
		t.Fatal("the todo line starts folded")
	}

	h.press("<Space>", "T")
	h.a.draw()
	for _, want := range []string{"▾ 1 of 3", "✓ Split the session store", "● Move the tests", "○ Update the docs"} {
		h.see(want)
	}
	if !h.struck("Split the session store") {
		t.Error("a done item is struck through")
	}

	// za on any of its rows folds it again, as on a fold of tool calls.
	h.press("G", "za")
	h.a.draw()
	h.see("▸ 1 of 3 · Move the tests")
	if strings.Contains(h.screen(), "Update the docs") {
		t.Fatal("za folds the todo list")
	}

	for i := range v.Todos {
		v.Todos[i].State = model.TodoDone
	}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("▸ 3 of 3")

	// The next message leaves the done list behind; <leader>T still shows it.
	e := model.Event{Kind: model.EventMessage, From: model.User, Text: "what is 2+2?"}
	h.a.apply(model.Update{Kind: model.UpdateEvent, Workspace: "demo", Session: v.Name, Event: &e})
	h.a.draw()
	if strings.Contains(h.screen(), "3 of 3") {
		t.Fatalf("a done list stays after the next message:\n%s", h.screen())
	}
	h.press("<Space>", "T")
	h.a.draw()
	h.see("▾ 3 of 3")
}

func TestSessionsListShowsEachSessionsTodoProgress(t *testing.T) {
	h := start(t)
	h.openDemo()
	v := h.a.sessions["auth-refactor"]
	v.Todos = []model.Todo{
		{ID: "1", Text: "Split the session store", State: model.TodoDone},
		{ID: "2", Text: "Move the tests", State: model.TodoActive},
		{ID: "3", Text: "Update the docs", State: model.TodoPending},
	}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("1/3 · Move the tests")

	for i := range v.Todos {
		v.Todos[i].State = model.TodoDone
	}
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	h.see("3/3 done")
}

// struck says the first cell of want on screen is struck through.
func (h *neoharness) struck(want string) bool {
	h.t.Helper()
	cells, w, _ := h.s.GetContents()
	for i, line := range strings.Split(h.screen(), "\n") {
		if j := strings.Index(line, want); j >= 0 {
			_, _, attr := cells[i*w+len([]rune(line[:j]))].Style.Decompose()
			return attr&tcell.AttrStrikeThrough != 0
		}
	}
	h.t.Fatalf("%q is not on screen", want)
	return false
}

func TestDoneTasksAreStruckThroughInChatsAndArtifacts(t *testing.T) {
	th := newTheme(256)
	src := "- [x] ship the `fix`\n- [ ] write the docs\n"
	for name, lines := range map[string][]Line{
		"chat":     renderMarkdown(src, 80, th, nil),
		"artifact": docRows(model.Artifact{Name: "doc", Session: "api", Version: 1}, src, 80, th),
	} {
		struck := map[string]bool{}
		for _, l := range lines {
			for _, sp := range l.Spans {
				_, _, attr := sp.Style.Decompose()
				struck[strings.TrimSpace(sp.Text)] = attr&tcell.AttrStrikeThrough != 0
			}
		}
		if !struck["ship the fix"] {
			t.Errorf("%s: a done task is struck through, code too: %v", name, struck)
		}
		if struck["write the docs"] {
			t.Errorf("%s: an open task is not struck through", name)
		}
	}
}
