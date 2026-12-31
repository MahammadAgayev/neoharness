package lua

import (
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestASignalRunsItsHandler(t *testing.T) {
	f := newFake()
	f.sessions = []protocol.SessionView{{Name: "api", State: protocol.StateRunning}}
	engine(t, f, `
local nh = require("neoharness")
nh.on("turn.done", function(ctx, ev)
  nh.call("session.send", { project = ctx.project, session = ctx.session, text = "next: " .. ev.why })
end)`)
	f.updates <- protocol.Update{Kind: protocol.UpdatePluginEvent, PluginEvent: &protocol.PluginEvent{
		PluginTarget: protocol.PluginTarget{Project: "demo", Session: "api"}, Name: "turn.done", Data: map[string]any{"why": "done"},
	}}
	waitFor(t, f, `send demo/api "next: done"`)
}

func waitFor(t *testing.T, f *fakeServer, want string) {
	t.Helper()
	for range 200 {
		if f.saw() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the server saw %q, want %q", f.saw(), want)
}

func TestSignalsReachHandlersInOrder(t *testing.T) {
	f := newFake()
	f.sessions = []protocol.SessionView{{Name: "api", State: protocol.StateIdle}}
	f.updates = make(chan protocol.Update, 64)
	engine(t, f, `
local nh = require("neoharness")
nh.on("session.state", function(ctx, ev)
  nh.call("session.stop", { project = ctx.project, session = ev.new })
end)`)
	want := ""
	for i := range 30 {
		s := protocol.StateRunning
		if i%2 == 1 {
			s = protocol.StateIdle
		}
		f.updates <- protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", View: &protocol.SessionView{Name: "api", State: s}}
		if want != "" {
			want += "; "
		}
		want += "stop demo/" + string(s)
	}
	waitFor(t, f, want)
}
