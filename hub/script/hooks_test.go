package script

import (
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestASignalRunsItsHandler(t *testing.T) {
	f := newFake()
	f.threads = []model.ThreadView{{Name: "api", State: model.StateRunning}}
	engine(t, f, `
local nh = require("neoharness")
nh.on("turn.done", function(ev)
  nh.call("session.send", { project = ev.project, session = ev.session, text = "next: " .. ev.new })
end)`)
	f.updates <- model.Update{Kind: model.UpdateThread, Workspace: "demo", View: &model.ThreadView{Name: "api", State: model.StateIdle}}
	waitFor(t, f, `send demo/api "next: idle"`)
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
	t.Fatalf("the hub saw %q, want %q", f.saw(), want)
}
