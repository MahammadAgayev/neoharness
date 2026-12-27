package script

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestUIOpenRequiresATUIAndReturnsAFileLocation(t *testing.T) {
	e := engine(t, newFake(), `
neoharness.action{ name = "readme", run = function()
  local ok, err = neoharness.ui.open{ path = "doc/readme.md", line = 17 }
  assert(ok, err)
end }`)
	if _, err := e.Call(Ctx{}, "readme", nil); err == nil || !strings.Contains(err.Error(), "needs a key or a command") {
		t.Fatalf("call without a TUI: %v", err)
	}
	reply, err := e.Call(Ctx{UI: true}, "readme", nil)
	out, ok := reply.(protocol.UIReply)
	if err != nil || !ok || len(out.Effects) != 1 || out.Effects[0].Action != "ui.open" ||
		out.Effects[0].Args["path"] != "doc/readme.md" || out.Effects[0].Args["line"] != 17.0 {
		t.Fatalf("call from a TUI: %v, %v", reply, err)
	}
}
