package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
)

// actionServer is the fake server with actions.
type actionServer struct {
	*fakeClient
	calls []serverapi.Call
}

func (d *actionServer) Actions() ([]protocol.Action, error) {
	return []protocol.Action{{Name: "review", Where: "server", Args: map[string]string{"pr": "number"}}}, nil
}
func (d *actionServer) Do(c serverapi.Call) (json.RawMessage, error) {
	d.calls = append(d.calls, c)
	return json.RawMessage(`{"opened":"review-42"}`), nil
}

func TestDoRunsAServerActionFromHere(t *testing.T) {
	h := start(t)
	d := &actionServer{fakeClient: h.srv}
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

func TestBindRunsActionsHereAndInTheServer(t *testing.T) {
	h := start(t)
	p := h.useConfig(`
local nh = require("neoharness")
nh.action{ name = "hello", where = "tui", args = { who = "string" },
  run = function(ctx, args) return "hi " .. args.who .. " in " .. ctx.project end }
nh.bind("gS", "ui.sessions_all")
nh.bind("gH", "hello", { args = { who = "you" } })
`, func(c serverapi.Call) protocol.UIReply {
		return protocol.UIReply{Result: "hi " + c.Args["who"].(string) + " in " + c.Project}
	})
	if h.a.notice != "" {
		t.Fatalf("bind and action should load quietly, got %q", h.a.notice)
	}
	h.press("g", "H")
	if c := p.call(t); c.Name != "hello" || c.Args["who"] != "you" || c.Project != "demo" {
		t.Fatalf("gH should run the server's hello with its args, got %+v", c)
	}
	if h.a.notice != "hi you in demo" {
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
}

func TestKeymapSetStillWorksAndSaysItsNewName(t *testing.T) {
	h := start(t)
	h.a.useInit(`neoharness.keymap.set("n", "gS", ":sessions all<CR>")`)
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
	p := h.useConfig(`neoharness.bind("gP", function() end)`, func(c serverapi.Call) protocol.UIReply {
		if c.Kind == "answer" {
			return protocol.UIReply{Effects: []protocol.UIEffect{{Notice: "chose beta " + c.Args["value"].(string)}}}
		}
		return protocol.UIReply{Prompt: &protocol.UIPrompt{Token: "1", Title: "pick", Items: []protocol.UIChoice{{ID: "1", Title: "alpha"}, {ID: "2", Title: "beta", Detail: "b"}}}}
	})
	h.press("g", "P")
	if h.a.picker == nil || h.a.picker.title != "pick" {
		t.Fatal("ui.select should open the picker")
	}
	h.press("b", "e", "t", "<CR>")
	p.call(t)
	if c := p.call(t); c.Kind != "answer" || c.Args["value"] != "2" {
		t.Fatalf("the choice should go back as an answer, got %+v", c)
	}
	h.waitPlugin(func() bool { return h.a.notice == "chose beta 2" })
}

func TestBindToAServerActionWithNoDotRunsIt(t *testing.T) {
	h := start(t)
	d := &actionServer{fakeClient: h.srv}
	h.a.c = d
	h.a.useInit(`
local nh = require("neoharness")
nh.action{ name = "review", args = { pr = "number" }, run = function() end }
nh.bind("gR", "review", { args = { pr = 7 } })
`)
	if h.a.notice != "" {
		t.Fatalf("init.lua should load quietly; got %q", h.a.notice)
	}
	h.press("g", "R")
	if len(d.calls) != 1 || d.calls[0].Name != "review" || d.calls[0].Args["pr"] != 7.0 {
		t.Fatalf("gR should run the server's review; calls %+v", d.calls)
	}
}

func TestABindForAFiletypeWorksOnlyThere(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.useConfig(`neoharness.bind("gZ", function() neoharness.notify("in a chat") end, { ft = "chat" })`, func(serverapi.Call) protocol.UIReply {
		return protocol.UIReply{Effects: []protocol.UIEffect{{Notice: "in a chat"}}}
	})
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
	for _, a := range protocol.UIActions {
		listed[a.Name] = true
		if _, ok := uiActions()[a.Name]; !ok {
			t.Errorf("%s is listed but the TUI does not run it", a.Name)
		}
	}
	for name := range uiActions() {
		if !listed[name] {
			t.Errorf("the TUI runs %s but protocol.UIActions does not list it", name)
		}
	}
}

func TestAKeyAfterABindToALuaFunctionSeesWhatItDid(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.useConfig(`neoharness.bind("gz", function() neoharness.cmd("sessions all") end)`, func(serverapi.Call) protocol.UIReply {
		time.Sleep(50 * time.Millisecond)
		return protocol.UIReply{Effects: []protocol.UIEffect{{Cmd: "sessions all"}}}
	})
	h.press("g", "z")
	if h.a.cur.Buf.Kind != KindAllSessions {
		t.Fatalf("the server answered in time, so gz should have run its command before the next key; window shows %v", h.a.cur.Buf.Kind)
	}
}

func TestABindToASlowLuaFunctionLetsTheNextKeyGo(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.useConfig(`neoharness.bind("gz", function() end)`, func(serverapi.Call) protocol.UIReply {
		time.Sleep(600 * time.Millisecond)
		return protocol.UIReply{Effects: []protocol.UIEffect{{Cmd: "sessions all"}}}
	})
	start := time.Now()
	h.press("g", "z")
	if took := time.Since(start); took < 150*time.Millisecond || took > 500*time.Millisecond {
		t.Fatalf("a key should wait about %v for the server, then go on; it took %v", bindWait, took)
	}
	if h.a.cur.Buf.Kind == KindAllSessions {
		t.Fatal("the reply was not there yet")
	}
	h.press("j")
	h.waitPlugin(func() bool { return h.a.cur.Buf.Kind == KindAllSessions })
}
