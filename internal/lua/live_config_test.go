package lua

import (
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestABindCanChangeTheCallingTUIsColorsAndOptions(t *testing.T) {
	e := engine(t, newFake(), `
neoharness.o.equalalways = true
local o = neoharness.o
neoharness.bind("gz", function()
  neoharness.hl("Wait", { fg = "#ff0000" })
  o.equalalways = not o.equalalways
end)
neoharness.action{ name="defaults", run=function() return o.equalalways end }
`)
	b := e.UI().Binds[0]
	out, err := e.Call(scripting.Ctx{UI: true}, b.Action, nil)
	if err != nil {
		t.Fatal(err)
	}
	effects := out.(protocol.UIReply).Effects
	if len(effects) != 2 || effects[0].Action != "config.highlight" || effects[0].Args["group"] != "Wait" ||
		effects[1].Action != "config.options" || effects[1].Args["equalalways"] != false {
		t.Fatalf("effects: %+v", effects)
	}
	out, err = e.Call(scripting.Ctx{}, "defaults", nil)
	if err != nil || out != true {
		t.Fatalf("the calling TUI's option leaked into the server: %v, %v", out, err)
	}
	out, err = e.Call(scripting.Ctx{UI: true, UIOptions: map[string]any{"equalalways": false}}, b.Action, nil)
	if err != nil {
		t.Fatal(err)
	}
	effects = out.(protocol.UIReply).Effects
	if len(effects) != 2 || effects[1].Args["equalalways"] != true {
		t.Fatalf("the next bind should see the TUI's current value: %+v", effects)
	}
}
