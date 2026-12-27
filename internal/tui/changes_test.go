package tui

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func applyAll(h *neoharness, evs ...protocol.Event) {
	for _, e := range evs {
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main", Event: &e})
	}
	h.a.draw()
}

func TestTheFoldCountsWhatTheTurnChanged(t *testing.T) {
	h := start(t)
	h.openDemo()
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Edit", Detail: "server/waits.go", ID: "tu1"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu1", Added: 10, Removed: 3},
		protocol.Event{Kind: protocol.EventTool, Tool: "Edit", Detail: "server/waits.go", ID: "tu2"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu2", Added: 2},
		protocol.Event{Kind: protocol.EventTool, Tool: "Bash", Detail: "go test ./app", ID: "tu3"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu3", Rows: 41},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
	h.see("▸ 3 tool calls · +12 −3")
	h.press("<Esc>", "/3 tool calls", "<CR>", "za")
	h.a.draw()
	// Two edits of one file show each, in order.
	h.see("Edit  server/waits.go  +10 −3")
	h.see("Edit  server/waits.go  +2")
	h.see("Bash  go test ./app  41 rows")
}

func TestATurnWithNoChangeShowsNoCount(t *testing.T) {
	h := start(t)
	h.openDemo()
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Read", Detail: "a.go", ID: "tu1"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu1", Rows: 3},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
	h.see("▸ 1 tool call")
	h.press("<Esc>", "/1 tool call", "<CR>", "za")
	h.a.draw()
	h.see("Read  a.go  3 rows")
	applyAll(h,
		protocol.Event{Kind: protocol.EventTool, Tool: "Bash", Detail: "true", ID: "tu2"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu2", Rows: 1},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
	h.press("<Esc>", "G", "?1 tool call", "<CR>", "za")
	h.a.draw()
	h.see("Bash  true  1 row")
	if strings.Contains(h.screen(), "1 rows") {
		t.Fatal("one row is called 1 rows")
	}
	if strings.Contains(h.screen(), "+0") {
		t.Fatalf("a turn with no change shows a count:\n%s", h.screen())
	}
}

// aTurn is a message, then two edits of one file, a test run and a third
// edit of another file.
func aTurn(h *neoharness) {
	h.srv.tools = map[string]protocol.ToolResult{
		"tu1": {ID: "tu1", File: "/p/server/waits.go", Hunks: []protocol.Hunk{{OldStart: 4, OldLines: 2, NewStart: 4, NewLines: 2, Lines: []string{" keep", "-old one", "+new one"}}}},
		"tu2": {ID: "tu2", File: "/p/server/waits.go", Hunks: []protocol.Hunk{{OldStart: 20, OldLines: 1, NewStart: 20, NewLines: 2, Lines: []string{" ctx", "+added line"}}}},
		"tu3": {ID: "tu3", Output: "ok  app\nPASS\n"},
		"tu4": {ID: "tu4", File: "/p/docs/usage.md", Hunks: []protocol.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+# Usage"}}}},
	}
	applyAll(h,
		protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "fix the waits"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Edit", Detail: "/p/server/waits.go", ID: "tu1"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu1", Added: 1, Removed: 1},
		protocol.Event{Kind: protocol.EventTool, Tool: "Edit", Detail: "/p/server/waits.go", ID: "tu2"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu2", Added: 1},
		protocol.Event{Kind: protocol.EventTool, Tool: "Bash", Detail: "go test ./app", ID: "tu3"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu3", Rows: 2},
		protocol.Event{Kind: protocol.EventTool, Tool: "Write", Detail: "/p/docs/usage.md", ID: "tu4"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu4", Added: 1},
		protocol.Event{Kind: protocol.EventText, Text: "done"},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
}

func TestEnterOnAToolCallOpensItsOutput(t *testing.T) {
	h := start(t)
	h.openDemo()
	aTurn(h)
	h.press("<Esc>", "/4 tool calls", "<CR>", "za", "/go test", "<CR>", "<CR>")
	h.a.draw()
	if h.a.cur.Buf.Kind != KindTool {
		t.Fatalf("<CR> on a tool call shows %v", h.a.cur.Buf.Kind)
	}
	h.see("PASS")
	h.press("<C-o>")
	if h.a.cur.Buf.Kind != KindChat {
		t.Fatal("<C-o> does not go back to the chat")
	}
}

func TestDiffShowsTheTurnByFile(t *testing.T) {
	h := start(t)
	h.openDemo()
	aTurn(h)
	h.press("<Esc>", "/fix the waits", "<CR>", ":diff turn", "<CR>")
	h.a.draw()
	if h.a.cur.Buf.Kind != KindTool {
		t.Fatalf(":diff shows %v: %q", h.a.cur.Buf.Kind, h.a.notice)
	}
	scr := h.screen()
	w, u := strings.Index(scr, "/p/server/waits.go"), strings.Index(scr, "/p/docs/usage.md")
	first, second := strings.Index(scr, "+new one"), strings.Index(scr, "+added line")
	if w < 0 || u < w || first < w || second < first || u < second {
		t.Fatalf("want waits.go's two edits in order, then usage.md:\n%s", scr)
	}
	if strings.Contains(scr, "PASS") {
		t.Fatal(":diff shows a command's output")
	}
	// ]c goes from change to change; gf opens the file at its line.
	h.press("gg", "]c")
	if l := h.a.line(h.a.cur); l.Item != "/p/server/waits.go" || l.Src != 4 {
		t.Fatalf("]c is on %q:%d", l.Item, l.Src)
	}
	h.press("]c", "]c")
	if l := h.a.line(h.a.cur); l.Item != "/p/docs/usage.md" {
		t.Fatalf("the third ]c is on %q", l.Item)
	}
	h.press("[c")
	var ran string
	h.a.runTTY = func(dir string, command ...string) error { ran = strings.Join(command, " "); return nil }
	t.Setenv("VISUAL", "sh")
	h.press("gf")
	if ran != "sh +20 /p/server/waits.go" {
		t.Fatalf("gf ran %q", ran)
	}
}

func TestDiffOnATurnThatChangedNothingSaysSo(t *testing.T) {
	h := start(t)
	h.openDemo()
	applyAll(h,
		protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "read it"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Read", Detail: "a.go", ID: "tu1"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu1", Rows: 3},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
	h.press("<Esc>", "/read it", "<CR>", ":diff turn", "<CR>")
	if h.a.cur.Buf.Kind != KindChat || !strings.Contains(h.a.notice, "changed no file") {
		t.Fatalf("buffer %v, notice %q", h.a.cur.Buf.Kind, h.a.notice)
	}
}

// A turn starts at any message, yours or another session's; in the prompt,
// :diff is about the last turn.
func TestDiffTakesTheTurnUnderTheCursor(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.srv.tools = map[string]protocol.ToolResult{
		"tu1": {ID: "tu1", File: "/p/a.md", Hunks: []protocol.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+first turn"}}}},
		"tu2": {ID: "tu2", File: "/p/b.md", Hunks: []protocol.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+second turn"}}}},
	}
	applyAll(h,
		protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "write a"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Write", Detail: "/p/a.md", ID: "tu1"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu1", Added: 1},
		protocol.Event{Kind: protocol.EventTurnEnd},
		protocol.Event{Kind: protocol.EventMessage, From: "api", Text: "now write b"},
		protocol.Event{Kind: protocol.EventTool, Tool: "Write", Detail: "/p/b.md", ID: "tu2"},
		protocol.Event{Kind: protocol.EventToolDone, ID: "tu2", Added: 1},
		protocol.Event{Kind: protocol.EventTurnEnd},
	)
	h.press("i", "<Esc>", ":diff turn", "<CR>")
	h.a.draw()
	if scr := h.screen(); !strings.Contains(scr, "+second turn") || strings.Contains(scr, "+first turn") {
		t.Fatalf(":diff from the prompt shows the wrong turn:\n%s", scr)
	}
	h.press("<C-o>", "<Esc>", "/write a", "<CR>", ":diff turn", "<CR>")
	h.a.draw()
	if scr := h.screen(); !strings.Contains(scr, "+first turn") || strings.Contains(scr, "+second turn") {
		t.Fatalf(":diff on the first turn shows:\n%s", scr)
	}
}
