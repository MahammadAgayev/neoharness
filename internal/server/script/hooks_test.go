package script

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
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

func TestSystemCallsBackWithCodeAndBothStreams(t *testing.T) {
	send := `function(r) nh.call("session.send", { project = "demo", session = "api", text = r.code .. " [" .. r.stdout .. "] [" .. r.stderr:sub(1, 7) .. "]" }) end`
	for name, c := range map[string]struct{ body, want string }{
		"failure": {`nh.system({ "sh", "-c", "echo out; echo err >&2; exit 3" }, ` + send + `)`, "3 [out\\n] [err\\n]"},
		"missing": {`nh.system({ "/no/such/command" }, ` + send + `)`, "-1 [] [fork/ex]"},
		"defer":   {`nh.defer(10, function() nh.call("session.send", { project = "demo", session = "api", text = "deferred" }) end)`, "deferred"},
		"number":  {`nh.system({ "echo", 5 }, ` + send + `)`, "0 [5\\n] []"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			e := engine(t, f, "local nh = require(\"neoharness\")\nnh.action{ name = \"go\", run = function() "+c.body+" end }")
			if _, err := e.Call(Ctx{}, "go", nil); err != nil {
				t.Fatal(err)
			}
			waitFor(t, f, `send demo/api "`+c.want+`"`)
		})
	}
	e := engine(t, newFake(), `neoharness.action{ name = "bad", run = function() neoharness.system({}) end }`)
	if _, err := e.Call(Ctx{}, "bad", nil); err == nil || !strings.Contains(err.Error(), "needs a command") {
		t.Fatalf("system with no command gave %v", err)
	}
}
