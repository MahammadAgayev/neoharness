package lua

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func pluginEngine(t *testing.T, h scripting.Server, src string) (*Engine, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "mine.lua"), []byte("local nh = neoharness\n"+src), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(h, testLogger(t), dir, Source{"init.lua", `neoharness.use("mine")`})
	t.Cleanup(e.Close)
	return e, err
}

func TestAPromptWaitsWithoutHoldingLua(t *testing.T) {
	e, err := pluginEngine(t, newFake(), `
nh.action{ name = "choose", command = "choose", run = function()
  nh.ui.notify("asking")
  local ok, choice = pcall(nh.ui.pick, { title = "a color", items = {{id="blue", title="Blue"}, "red"} })
  assert(ok and choice == "blue")
  local value, err = nh.ui.input{ title = "a label", value = "cold", placeholder = "short" }
  nh.call("ui.sessions")
  return choice .. " " .. tostring(value) .. " " .. tostring(err)
end }
nh.action{ name = "ping", run = function() return "pong" end }`)
	if err != nil {
		t.Fatal(err)
	}
	if e.UI().Commands["choose"] != "choose" {
		t.Fatalf("commands %v", e.UI().Commands)
	}
	call := func(kind, name string, args map[string]any) protocol.UIReply {
		t.Helper()
		out, err := e.Call(scripting.Ctx{Project: "demo", Kind: kind, UI: true}, name, args)
		if err != nil {
			t.Fatal(err)
		}
		return out.(protocol.UIReply)
	}
	first := call("", "choose", nil)
	if p := first.Prompt; p == nil || p.Title != "a color" || p.Items[0].ID != "blue" || p.Items[1].ID != "red" || first.Effects[0].Notice != "asking" {
		t.Fatalf("first reply %+v", first)
	}
	if r := call("", "ping", nil); r.Result != "pong" {
		t.Fatalf("another action gave %+v while the prompt waits", r)
	}
	second := call("answer", first.Prompt.Token, map[string]any{"value": "blue"})
	if p := second.Prompt; p == nil || !p.Input || p.Value != "cold" || p.Title != "a label · short" {
		t.Fatalf("second reply %+v", second)
	}
	last := call("answer", second.Prompt.Token, nil)
	if last.Result != "blue nil cancelled" || len(last.Effects) != 1 || last.Effects[0].Action != "ui.sessions" {
		t.Fatalf("last reply %+v", last)
	}
	if _, err := e.Call(scripting.Ctx{Kind: "answer", UI: true}, first.Prompt.Token, nil); err == nil {
		t.Fatal("a prompt was answered twice")
	}
	if got, err := e.Call(scripting.Ctx{}, "choose", nil); err == nil {
		t.Fatalf("a prompt with no TUI gave %v", got)
	}
}

func TestATUIThatLeavesEndsItsAction(t *testing.T) {
	e, err := pluginEngine(t, newFake(), `
nh.action{ name = "slow", run = function() nh.exec({"sleep", "30"}) end }`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.Call(scripting.Ctx{UI: true, Request: ctx}, "slow", nil); err == nil {
		t.Fatal("the action outlived its request")
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		running := 0
		if err := e.onLua(func() error { running = e.inFlight; return nil }); err != nil {
			t.Fatal(err)
		}
		if running == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the command still runs")
		}
	}
}

func TestBindsNameTheActionTheyRun(t *testing.T) {
	e, err := pluginEngine(t, newFake(), `
nh.action{ name = "made", run = function() end }
nh.bind("a", "made")
nh.bind("b", "ui.sessions", { ft = "chat", mode = {"n", "i"} })
nh.bind("c", ":ls<CR>")
nh.bind("d", function() return "ran" end)
nh.unbind("e")`)
	if err != nil {
		t.Fatal(err)
	}
	binds := e.UI().Binds
	if len(binds) != 6 || binds[0].Action != "made" || binds[1].Action != "ui.sessions" || binds[1].FT != "chat" || binds[1].Insert || !binds[2].Insert ||
		binds[3].Keys != ":ls<CR>" || binds[3].Action != "" || !binds[5].Remove {
		t.Fatalf("binds %+v", binds)
	}
	if got, err := e.Call(scripting.Ctx{}, binds[4].Action, nil); err != nil || got != "ran" {
		t.Fatalf("the bound function gave %v, %v", got, err)
	}
}

type drawingServer struct {
	*fakeServer
	widgets chan []protocol.Widget
	notices chan string
}

func (d *drawingServer) Sessions(string) ([]protocol.SessionView, error) {
	return []protocol.SessionView{{Name: "api", Workspace: "demo"}}, nil
}
func (d *drawingServer) SetWidgets(_, _ string, w []protocol.Widget) { d.widgets <- w }
func (d *drawingServer) PluginNotice(_, text string)                 { d.notices <- text }

func TestAStuckWidgetStopsAndTheOthersDraw(t *testing.T) {
	d := &drawingServer{newFake(), make(chan []protocol.Widget, 8), make(chan string, 8)}
	_, err := pluginEngine(t, d, `
nh.ui.widget{ place = "above_prompt", order = 2, render = function() while true do end end }
nh.ui.widget{ place = "above_prompt", order = 3, render = function(ctx) return {{ ctx.session, { text = "a\nb", hl = "Run" } }} end }
nh.ui.widget{ place = "above_prompt", order = 1, render = function() return {{ tostring(nh.state.set{ key = "k", value = 1 }) }} end }`)
	if err != nil {
		t.Fatal(err)
	}
	got := <-d.widgets
	if len(got) != 2 || got[0].Rows[0][0].Text != "nil" || got[1].Rows[0][0].Text != "api" || got[1].Rows[0][1].Text != "a b" {
		t.Fatalf("widgets %+v", got)
	}
	if text := <-d.notices; !strings.Contains(text, "plugin mine: stopped after 20ms") {
		t.Fatalf("notice %q", text)
	}
}
