package app

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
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
	h.press("<Esc>", "G", "za")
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
	if h.a.ed.Cur.Buf.Kind != buffers.KindTool {
		t.Fatalf("<CR> on a tool call shows %v", h.a.ed.Cur.Buf.Kind)
	}
	h.see("PASS")
	h.press("<C-o>")
	if h.a.ed.Cur.Buf.Kind != buffers.KindChat {
		t.Fatal("<C-o> does not go back to the chat")
	}
}

func TestEnterOnAnEditOpensItsDiff(t *testing.T) {
	h := start(t)
	h.openDemo()
	aTurn(h)
	h.press("<Esc>", "/4 tool calls", "<CR>", "za", "/waits.go", "<CR>", "<CR>")
	h.a.draw()
	h.see("+new one")
	h.press("gg", "]c")
	if l := h.a.ed.Line(h.a.ed.Cur); l.Item != "/p/server/waits.go" || l.Src != 4 {
		t.Fatalf("]c is on %q:%d", l.Item, l.Src)
	}
	var ran string
	h.a.runTTY = func(dir string, command ...string) error { ran = strings.Join(command, " "); return nil }
	t.Setenv("VISUAL", "sh")
	h.press("gf")
	if ran != "sh +4 /p/server/waits.go" {
		t.Fatalf("gf ran %q", ran)
	}
}
