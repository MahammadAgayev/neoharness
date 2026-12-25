package tui

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func applyAll(h *neoharness, evs ...model.Event) {
	for _, e := range evs {
		h.a.apply(model.Update{Kind: model.UpdateEvent, Workspace: "demo", Thread: model.Coordinator, Event: &e})
	}
	h.a.draw()
}

func TestTheFoldCountsWhatTheTurnChanged(t *testing.T) {
	h := start(t)
	h.openDemo()
	applyAll(h,
		model.Event{Kind: model.EventTool, Tool: "Edit", Detail: "hub/waits.go", ID: "tu1"},
		model.Event{Kind: model.EventToolDone, ID: "tu1", Added: 10, Removed: 3},
		model.Event{Kind: model.EventTool, Tool: "Edit", Detail: "hub/waits.go", ID: "tu2"},
		model.Event{Kind: model.EventToolDone, ID: "tu2", Added: 2},
		model.Event{Kind: model.EventTool, Tool: "Bash", Detail: "go test ./hub", ID: "tu3"},
		model.Event{Kind: model.EventToolDone, ID: "tu3", Rows: 41},
		model.Event{Kind: model.EventTurnEnd},
	)
	h.see("▸ 3 tool calls · +12 −3")
	h.press("<Esc>", "/3 tool calls", "<CR>", "za")
	h.a.draw()
	// Two edits of one file show each, in order.
	h.see("Edit  hub/waits.go  +10 −3")
	h.see("Edit  hub/waits.go  +2")
	h.see("Bash  go test ./hub  41 rows")
}

func TestATurnWithNoChangeShowsNoCount(t *testing.T) {
	h := start(t)
	h.openDemo()
	applyAll(h,
		model.Event{Kind: model.EventTool, Tool: "Read", Detail: "a.go", ID: "tu1"},
		model.Event{Kind: model.EventToolDone, ID: "tu1", Rows: 3},
		model.Event{Kind: model.EventTurnEnd},
	)
	h.see("▸ 1 tool call")
	if strings.Contains(h.screen(), "+0") {
		t.Fatalf("a turn with no change shows a count:\n%s", h.screen())
	}
}
