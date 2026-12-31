package app

import (
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/gdamore/tcell/v2"
)

func TestABindAppliesOptionsAndHighlightsFromTheServer(t *testing.T) {
	h := start(t)
	h.useConfig(`neoharness.bind("gz", function() end)`, func(c serverapi.Call) protocol.UIReply {
		if c.UIOptions["equalalways"] != true {
			return protocol.UIReply{}
		}
		return protocol.UIReply{Effects: []protocol.UIEffect{
			{Action: "config.highlight", Args: map[string]any{"group": "Wait", "style": map[string]any{"fg": "#ff0000"}}},
			{Action: "config.options", Args: map[string]any{"equalalways": false, "leader": ","}},
		}}
	})
	h.press("gz")
	fg, _, _ := h.a.th.Wait.Decompose()
	if h.a.option("equalalways") || h.a.leader() != "," || h.a.ed.Maps.Binds[",s"] == nil || fg != tcell.NewRGBColor(255, 0, 0) {
		t.Fatalf("effects did not reach the TUI: %v, %q, %v", h.a.option("equalalways"), h.a.leader(), fg)
	}
}
