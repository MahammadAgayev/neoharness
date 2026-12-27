package script

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// fakeHub records what the actions asked of it.
type fakeHub struct {
	Server
	mu       sync.Mutex
	calls    []string
	updates  chan model.Update
	sessions []model.SessionView
}

func newFake() *fakeHub { return &fakeHub{updates: make(chan model.Update, 8)} }

func (f *fakeHub) PluginContext(t model.PluginTarget) model.PluginTarget { return t }
func (f *fakeHub) PluginTurnContext(model.PluginTarget) context.Context  { return context.Background() }
func (f *fakeHub) SetWidgets(string, string, []model.Widget)             {}
func (f *fakeHub) PluginNotice(string, string)                           {}

func (f *fakeHub) did(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}
func (f *fakeHub) saw() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "; ")
}
func (f *fakeHub) Workspaces() []model.WorkspaceView { return []model.WorkspaceView{{Name: "demo"}} }
func (f *fakeHub) Sessions(p string) ([]model.SessionView, error) {
	return f.sessions, nil
}
func (f *fakeHub) OpenSession(p, by, name, brief string) error {
	return f.did(fmt.Sprintf("open %s/%s %q", p, name, brief))
}
func (f *fakeHub) Send(p, from, to, text string, _ ...[]byte) error {
	return f.did(fmt.Sprintf("send %s/%s %q", p, to, text))
}
func (f *fakeHub) Stop(p, s string) error                     { return f.did("stop " + p + "/" + s) }
func (f *fakeHub) Resolve(p, by, s string) error              { return f.did("resolve " + p + "/" + s) }
func (f *fakeHub) Reopen(p, s string) error                   { return f.did("reopen " + p + "/" + s) }
func (f *fakeHub) Artifacts(string) ([]model.Artifact, error) { return nil, nil }
func (f *fakeHub) Answer(p, s, id string, d model.Decision, msg string) error {
	return f.did(fmt.Sprintf("answer %s/%s %s %s", p, s, id, d))
}
func (f *fakeHub) ReadArtifact(p, n string) (model.Artifact, string, error) {
	return model.Artifact{}, "", fmt.Errorf("no artifact %q", n)
}
func (f *fakeHub) EditArtifact(p, n, text, _ string, base int, _ bool) (model.Artifact, string, error) {
	return model.Artifact{Name: n, Version: base + 1}, text, f.did(fmt.Sprintf("write %s/%s v%d", p, n, base))
}
func (f *fakeHub) Subscribe() (<-chan model.Update, func()) { return f.updates, func() {} }

func engine(t *testing.T, f *fakeHub, src string) *Engine {
	t.Helper()
	e, err := New(f, t.Logf, "", Source{"init.lua", src})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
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
	out, err := e.Call(Ctx{Project: "demo"}, "review", map[string]any{"pr": 42.0})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.saw(); got != `open demo/review-42 "Review PR #42"` {
		t.Fatalf("the server saw %s", got)
	}
	if m, _ := out.(map[string]any); m["opened"] != "review-42" {
		t.Fatalf("result %v", out)
	}
	if _, err := e.Call(Ctx{Project: "demo"}, "review", nil); err == nil || !strings.Contains(err.Error(), "needs pr") {
		t.Fatalf("a missing argument gave %v", err)
	}
	names := ""
	for _, a := range e.Actions() {
		names += a.Name + ":" + a.Where + " "
	}
	for _, want := range []string{"review:hub", "session.send:hub", "ui.sessions:tui"} {
		if !strings.Contains(names, want) {
			t.Fatalf("actions lack %s: %s", want, names)
		}
	}
}

func TestBuiltInsTakeTheProjectAndSessionTheyRunFrom(t *testing.T) {
	f := newFake()
	f.sessions = []model.SessionView{{Name: "api", Permission: &model.Permission{ID: "p1"}}}
	e := engine(t, f, "")
	c := Ctx{Project: "demo", Session: "api"}
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"session.send", map[string]any{"text": "go on"}},
		{"session.stop", nil},
		{"permission.allow", map[string]any{"session": "api"}},
		{"artifact.write", map[string]any{"name": "plan", "text": "# plan"}},
	} {
		if _, err := e.Call(c, call.name, call.args); err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
	}
	want := `send demo/api "go on"; stop demo/api; answer demo/api p1 allow; write demo/plan v0`
	if got := f.saw(); got != want {
		t.Fatalf("the server saw\n%s\nwant\n%s", got, want)
	}
	if _, err := e.Call(Ctx{}, "session.stop", nil); err == nil {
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
	_, err := e.Call(Ctx{}, "spin", nil)
	if err == nil || !strings.Contains(err.Error(), "stopped after") {
		t.Fatalf("a loop gave %v", err)
	}
	if _, err := e.Call(Ctx{Project: "demo", Session: "api"}, "session.stop", nil); err != nil {
		t.Fatalf("the engine should still run: %v", err)
	}
}

func TestALuaErrorIsOneLine(t *testing.T) {
	e := engine(t, newFake(), `require("neoharness").action{ name = "bad", run = function() error("broke") end }`)
	_, err := e.Call(Ctx{}, "bad", nil)
	if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "broke") {
		t.Fatalf("error %q", err)
	}
}
