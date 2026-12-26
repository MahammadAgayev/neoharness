package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
)

// doHub is the fake server with actions.
type doHub struct {
	*fakeClient
	calls []serverapi.Call
}

func (d *doHub) Actions() ([]model.Action, error) {
	return []model.Action{{Name: "review", Where: "hub", Args: map[string]string{"pr": "number"}}}, nil
}
func (d *doHub) Do(c serverapi.Call) (json.RawMessage, error) {
	d.calls = append(d.calls, c)
	return json.RawMessage(`{"opened":"review-42"}`), nil
}

func TestDoRunsAHubActionFromHere(t *testing.T) {
	h := start(t)
	d := &doHub{fakeClient: h.srv}
	h.a.c = d
	h.press(":do review pr=42", "<CR>")
	if len(d.calls) != 1 {
		t.Fatalf("calls %+v", d.calls)
	}
	c := d.calls[0]
	if c.Name != "review" || c.Project != "demo" || c.Session == "" || c.Args["pr"] != 42.0 {
		t.Fatalf("call %+v", c)
	}
	if !strings.Contains(h.a.notice, `"opened":"review-42"`) {
		t.Fatalf("the result should show; notice %q", h.a.notice)
	}
}

func TestBindRunsActionsAndTUIActionsRunHere(t *testing.T) {
	h := start(t)
	h.a.runConfig(`
local nh = require("neoharness")
nh.action{ name = "hello", where = "tui", args = { who = "string" },
  run = function(ctx, args) return "hi " .. args.who .. " in " .. ctx.project end }
nh.action{ name = "hubonly", run = function() end }
nh.bind("gS", "ui.sessions_all")
nh.bind("gH", "hello", { args = { who = "you" } })
`, "init.lua", false)
	if h.a.notice != "" {
		t.Fatalf("bind and action should load quietly, got %q", h.a.notice)
	}
	if act, ok := h.a.tuiActions["hubonly"]; !ok || act.fn != nil {
		t.Fatal("the TUI should know a server action by name and not run it")
	}
	h.press("g", "H")
	if h.a.notice != `"hi you in demo"` {
		t.Fatalf("gH gave %q", h.a.notice)
	}
	h.press("g", "S")
	if h.a.cur.Buf.Kind != KindAllSessions {
		t.Fatalf("gS opened %v", h.a.cur.Buf.Kind)
	}
	h.press(":do ui.notify text=done", "<CR>")
	if h.a.notice != "done" {
		t.Fatalf(":do ui.notify gave %q", h.a.notice)
	}
	h.press(":do hello", "<CR>")
	if !strings.Contains(h.a.notice, "hello needs who") {
		t.Fatalf("a missing argument gave %q", h.a.notice)
	}
}

func TestKeymapSetStillWorksAndSaysItsNewName(t *testing.T) {
	h := start(t)
	h.a.runConfig(`neoharness.keymap.set("n", "gS", ":sessions all<CR>")`, "init.lua", false)
	if !strings.Contains(h.a.notice, "keymap.set is now neoharness.bind") {
		t.Fatalf("notice %q", h.a.notice)
	}
	h.press("g", "S")
	if h.a.cur.Buf.Kind != KindAllSessions {
		t.Fatalf("the old map should still work; got %v", h.a.cur.Buf.Kind)
	}
}

func TestUISelectPicksAndCallsBack(t *testing.T) {
	h := start(t)
	h.a.runConfig(`neoharness.bind("gP", function()
  neoharness.ui.select({ "alpha", { label = "beta", detail = "b" } }, { prompt = "pick" }, function(item, i)
    neoharness.notify("chose " .. item.label .. " " .. i)
  end)
end)`, "init.lua", false)
	h.press("g", "P")
	if h.a.picker == nil || h.a.picker.title != "pick" {
		t.Fatal("ui.select should open the picker")
	}
	h.press("b", "e", "t", "<CR>")
	if h.a.notice != "chose beta 2" {
		t.Fatalf("notice %q", h.a.notice)
	}
}

func TestBindToAHubActionWithNoDotRunsIt(t *testing.T) {
	h := start(t)
	d := &doHub{fakeClient: h.srv}
	h.a.c = d
	h.a.runConfig(`
local nh = require("neoharness")
nh.action{ name = "review", args = { pr = "number" }, run = function() end }
nh.bind("gR", "review", { args = { pr = 7 } })
nh.action{ name = "enc", where = "tui", run = function() return nh.json.encode({ a = 1 }) end }
nh.action{ name = "sys", where = "tui", run = function() nh.system({ "true" }) end }
`, "init.lua", false)
	if h.a.notice != "" {
		t.Fatalf("init.lua should load quietly; got %q", h.a.notice)
	}
	h.press("g", "R")
	if len(d.calls) != 1 || d.calls[0].Name != "review" || d.calls[0].Args["pr"] != 7.0 {
		t.Fatalf("gR should run the server's review; calls %+v", d.calls)
	}
	h.press(":do enc", "<CR>")
	if h.a.notice != `"{\"a\":1}"` {
		t.Fatalf("json in a TUI action gave %q", h.a.notice)
	}
	h.press(":do sys", "<CR>")
	if !strings.Contains(h.a.notice, "runs in the server") {
		t.Fatalf("system in a TUI action gave %q", h.a.notice)
	}
}

func TestABindForAFiletypeWorksOnlyThere(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.runConfig(`neoharness.bind("gZ", function() neoharness.notify("in a chat") end, { ft = "chat" })`, "init.lua", false)
	h.press("g", "Z")
	if h.a.notice != "in a chat" {
		t.Fatalf("in a chat: notice %q", h.a.notice)
	}
	h.a.notify("", h.a.th.Fg)
	h.press(":sessions", "<CR>")
	if h.a.cur.Buf.Kind == KindChat {
		t.Fatal(":sessions did not leave the chat")
	}
	h.press("g", "Z")
	if h.a.notice == "in a chat" {
		t.Fatal("a chat's bind ran in the sessions list")
	}
}

// The TUI runs exactly the ui actions the server lists, so `neoharness
// actions` and :do see every one.
func TestTheTUIRunsExactlyTheListedUIActions(t *testing.T) {
	listed := map[string]bool{}
	for _, a := range model.UIActions {
		listed[a.Name] = true
		if _, ok := uiActions()[a.Name]; !ok {
			t.Errorf("%s is listed but the TUI does not run it", a.Name)
		}
	}
	for name := range uiActions() {
		if !listed[name] {
			t.Errorf("the TUI runs %s but model.UIActions does not list it", name)
		}
	}
}
