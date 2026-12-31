package lua

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// fakeServer records what the actions asked of it.
type fakeServer struct {
	scripting.Server
	mu       sync.Mutex
	calls    []string
	updates  chan protocol.Update
	sessions []protocol.SessionView
}

func newFake() *fakeServer { return &fakeServer{updates: make(chan protocol.Update, 8)} }

func (f *fakeServer) PluginContext(t protocol.PluginTarget) protocol.PluginTarget { return t }
func (f *fakeServer) PluginTurnContext(protocol.PluginTarget) context.Context {
	return context.Background()
}
func (f *fakeServer) DataDir(project string) string                { return "/data/" + project }
func (f *fakeServer) SetWidgets(string, string, []protocol.Widget) {}
func (f *fakeServer) PluginNotice(string, string)                  {}

func (f *fakeServer) did(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}
func (f *fakeServer) saw() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "; ")
}
func (f *fakeServer) Workspaces() []protocol.WorkspaceView {
	return []protocol.WorkspaceView{{Name: "demo"}, {Name: "-work-api", Label: "work/api"}}
}
func (f *fakeServer) Sessions(p string) ([]protocol.SessionView, error) {
	return f.sessions, nil
}
func (f *fakeServer) OpenSession(p, by, name, brief string) error {
	return f.did(fmt.Sprintf("open %s/%s %q", p, name, brief))
}
func (f *fakeServer) Send(p, from, to, text string, _ ...[]byte) error {
	return f.did(fmt.Sprintf("send %s/%s %q", p, to, text))
}
func (f *fakeServer) Stop(p, s string) error        { return f.did("stop " + p + "/" + s) }
func (f *fakeServer) Resolve(p, by, s string) error { return f.did("resolve " + p + "/" + s) }
func (f *fakeServer) Reopen(p, s string) error      { return f.did("reopen " + p + "/" + s) }
func (f *fakeServer) Answer(p, s, id string, d protocol.Decision, msg string) error {
	return f.did(fmt.Sprintf("answer %s/%s %s %s", p, s, id, d))
}
func (f *fakeServer) Subscribe() (<-chan protocol.Update, func()) { return f.updates, func() {} }

func engine(t *testing.T, f *fakeServer, src string) *Engine {
	t.Helper()
	e, err := New(f, testLogger(t), "", Source{"init.lua", src})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

func testLogger(t *testing.T) *slog.Logger {
	return slog.New(slog.NewTextHandler(t.Output(), nil))
}

func TestAnActionRunsAndCallsTheBuiltIns(t *testing.T) {
	f := newFake()
	e := engine(t, f, `
local nh = require("neoharness")
nh.action{ name = "review", title = "Review a PR", args = { pr = "number" },
  run = function(ctx, args)
    nh.call("session.open", { project = ctx.project, name = "review-" .. args.pr, brief = "Review PR #" .. args.pr })
    return { opened = "review-" .. args.pr }
  end }`)
	out, err := e.Call(scripting.Ctx{Project: "demo"}, "review", map[string]any{"pr": 42.0})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.saw(); got != `open demo/review-42 "Review PR #42"` {
		t.Fatalf("the server saw %s", got)
	}
	if m, _ := out.(map[string]any); m["opened"] != "review-42" {
		t.Fatalf("result %v", out)
	}
	if _, err := e.Call(scripting.Ctx{Project: "demo"}, "review", nil); err == nil || !strings.Contains(err.Error(), "needs pr") {
		t.Fatalf("a missing argument gave %v", err)
	}
	names := ""
	for _, a := range e.Actions() {
		names += a.Name + ":" + a.Where + " "
	}
	for _, want := range []string{"review:server", "session.send:server", "ui.sessions:tui"} {
		if !strings.Contains(names, want) {
			t.Fatalf("actions lack %s: %s", want, names)
		}
	}
}

func TestBuiltInsTakeTheProjectAndSessionTheyRunFrom(t *testing.T) {
	f := newFake()
	f.sessions = []protocol.SessionView{{Name: "api", Permission: &protocol.Permission{ID: "p1"}}}
	e := engine(t, f, "")
	c := scripting.Ctx{Project: "demo", Session: "api"}
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"session.send", map[string]any{"text": "go on"}},
		{"session.stop", nil},
		{"permission.allow", map[string]any{"session": "api"}},
	} {
		if _, err := e.Call(c, call.name, call.args); err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
	}
	want := `send demo/api "go on"; stop demo/api; answer demo/api p1 allow`
	if got := f.saw(); got != want {
		t.Fatalf("the server saw\n%s\nwant\n%s", got, want)
	}
	if _, err := e.Call(scripting.Ctx{}, "session.stop", nil); err == nil {
		t.Fatal("an action with no project should fail")
	}
	if _, err := e.Call(c, "ui.sessions", nil); err == nil || !strings.Contains(err.Error(), "runs in a TUI") {
		t.Fatalf("a ui action in the server gave %v", err)
	}
}

func TestALoopStopsAtTheLimit(t *testing.T) {
	f := newFake()
	e := engine(t, f, `require("neoharness").action{ name = "spin", run = function() while true do end end }`)
	e.limit = 100 * time.Millisecond
	_, err := e.Call(scripting.Ctx{}, "spin", nil)
	if err == nil || !strings.Contains(err.Error(), "stopped after") {
		t.Fatalf("a loop gave %v", err)
	}
	if _, err := e.Call(scripting.Ctx{Project: "demo", Session: "api"}, "session.stop", nil); err != nil {
		t.Fatalf("the engine should still run: %v", err)
	}
}

func TestALuaErrorIsOneLine(t *testing.T) {
	e := engine(t, newFake(), `require("neoharness").action{ name = "bad", run = function() error("broke") end }`)
	_, err := e.Call(scripting.Ctx{}, "bad", nil)
	if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "broke") {
		t.Fatalf("error %q", err)
	}
}

func TestAnActionTakesAProjectsLabel(t *testing.T) {
	f := &fakeServer{}
	e := engine(t, f, "")
	for _, project := range []string{"work/api", "-work-api"} {
		args := map[string]any{"project": project, "session": "fix", "text": "go on"}
		if _, err := e.Call(scripting.Ctx{Project: "demo"}, "session.send", args); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := f.saw(), `send -work-api/fix "go on"; send -work-api/fix "go on"`; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}
