package script

import (
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestASignalRunsItsHandler(t *testing.T) {
	f := newFake()
	f.sessions = []model.SessionView{{Name: "api", State: model.StateRunning}}
	engine(t, f, `
local nh = require("neoharness")
nh.on("turn.done", function(ctx, ev)
  nh.call("session.send", { project = ctx.project, session = ctx.session, text = "next: " .. ev.why })
end)`)
	f.updates <- model.Update{Kind: model.UpdatePluginEvent, PluginEvent: &model.PluginEvent{
		PluginTarget: model.PluginTarget{Project: "demo", Session: "api"}, Name: "turn.done", Data: map[string]any{"why": "done"},
	}}
	waitFor(t, f, `send demo/api "next: done"`)
}

func TestSystemCallsBackWithTheOutput(t *testing.T) {
	f := newFake()
	e := engine(t, f, `
local nh = require("neoharness")
nh.action{ name = "echo", run = function()
  nh.system({ "echo", "hi" }, function(r)
    nh.call("session.send", { project = "demo", session = "api", text = r.stdout .. r.code })
  end)
end }`)
	start := time.Now()
	if _, err := e.Call(Ctx{}, "echo", nil); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("system should not wait for the command")
	}
	waitFor(t, f, `send demo/api "hi\n0"`)
}

func waitFor(t *testing.T, f *fakeHub, want string) {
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
	f.sessions = []model.SessionView{{Name: "api", State: model.StateIdle}}
	f.updates = make(chan model.Update, 64)
	engine(t, f, `
local nh = require("neoharness")
nh.on("session.state", function(ctx, ev)
  nh.call("session.stop", { project = ctx.project, session = ev.new })
end)`)
	want := ""
	for i := range 30 {
		s := model.StateRunning
		if i%2 == 1 {
			s = model.StateIdle
		}
		f.updates <- model.Update{Kind: model.UpdateSession, Workspace: "demo", View: &model.SessionView{Name: "api", State: s}}
		if want != "" {
			want += "; "
		}
		want += "stop demo/" + string(s)
	}
	waitFor(t, f, want)
}
