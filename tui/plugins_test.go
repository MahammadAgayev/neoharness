package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func (h *neoharness) usePlugins(config string) {
	h.t.Helper()
	path := filepath.Join(h.t.TempDir(), "init.lua")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		h.t.Fatal(err)
	}
	h.a.loadConfig(path)
	p := h.a.plugins
	h.t.Cleanup(p.close)
	h.waitPlugin(func() bool { return p.commands != nil })
}

func (h *neoharness) useLocalPlugin(program string) {
	h.t.Helper()
	dir := h.t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "local.lua"), []byte(program), 0o600); err != nil {
		h.t.Fatal(err)
	}
	path := filepath.Join(dir, "init.lua")
	if err := os.WriteFile(path, []byte(`neoharness.use("local")`), 0o600); err != nil {
		h.t.Fatal(err)
	}
	h.a.loadConfig(path)
	h.t.Cleanup(h.a.plugins.close)
	h.waitPlugin(func() bool { return h.a.plugins.commands != nil })
}

func TestPluginWaitsForPickerAndInputWithoutHoldingLua(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.useLocalPlugin(`
local nh = require("neoharness")
nh.action{ name = "choose", command = "choose", where = "tui", run = function()
  nh.after(0, function() nh.log("timer ran while waiting") end, {side = "tui"})
  local ok, choice = pcall(nh.ui.pick, { title = "choose a color", items = {{id="blue", title="Blue"}} })
  assert(ok and choice == "blue")
  local value = nh.ui.input{ title = "enter a label", value = "cold" }
  nh.ui.notify(choice .. " " .. value)
end }`)
	h.press(":choose", "<CR>")
	h.waitPlugin(func() bool { return h.a.picker != nil && h.a.notice == "timer ran while waiting" })
	h.press("<CR>")
	h.waitPlugin(func() bool { return h.a.picker != nil && h.a.picker.title == "enter a label" })
	h.press("<CR>")
	h.waitPlugin(func() bool { return h.a.notice == "blue cold" })
}

func (h *neoharness) waitPlugin(ready func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		h.a.draw()
		time.Sleep(time.Millisecond)
	}
	if !ready() {
		h.t.Fatalf("plugin did not render:\n%s", h.screen())
	}
}

func recapState(v *model.SessionView, text string) {
	raw, _ := json.Marshal(text)
	v.Plugins = model.PluginState{"recap": {"text": raw}}
}

func TestBuiltinProgressPluginRendersPublishedState(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	path := filepath.Join(t.TempDir(), "init.lua")
	if err := os.WriteFile(path, []byte(`neoharness.use("progress")`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.loadConfig(path)
	defer h.a.plugins.close()
	v := h.a.sessions["api-tests"]
	v.Plugins = model.PluginState{"progress": {"estimate": json.RawMessage(`{"percent":45,"left":"run tests"}`)}}
	update := func() {
		h.a.onView(v)
		h.a.draw()
	}
	update()
	deadline := time.After(2 * time.Second)
	for h.rowOf("~45% · run tests") < 0 {
		select {
		case <-deadline:
			t.Fatalf("the plugin did not draw its result:\n%s", h.screen())
		default:
			for h.s.HasPendingEvent() {
				h.a.handle(h.s.PollEvent())
			}
			h.a.draw()
			time.Sleep(time.Millisecond)
		}
	}
	v.Plugins = nil
	update()
	if h.rowOf("~45% · run tests") >= 0 {
		t.Fatal("stale plugin result still drawn after the state was cleared")
	}
}

func TestTodoPluginOpensItsOwnLiveView(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	h.usePlugins(`neoharness.use("todo")`)
	v := h.a.sessions["api-tests"]
	v.Plugins = model.PluginState{"todo": {"list": json.RawMessage(`[{"id":"a","text":"make a cut","state":"active"}]`)}}
	h.a.onView(v)
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !ready() && time.Now().Before(deadline) {
			for h.s.HasPendingEvent() {
				h.a.handle(h.s.PollEvent())
			}
			h.a.draw()
			time.Sleep(time.Millisecond)
		}
		if !ready() {
			t.Fatalf("plugin did not render:\n%s", h.screen())
		}
	}
	wait(func() bool { return h.rowOf("▸ 0 of 1 · make a cut") >= 0 })
	h.press("<Space>", "T")
	wait(func() bool { return h.rowOf("▾ 0 of 1") >= 0 && h.rowOf("● make a cut") >= 0 })
	h.press(":todo", "<CR>")
	wait(func() bool { return h.a.cur.Buf.Kind == KindPlugin && h.rowOf("● make a cut") >= 0 })
}

func TestLuaWidgetActionTargetsOnlyTheChosenWidget(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	h.useLocalPlugin(`
local nh = require("neoharness")
local first, second = "first widget", "second widget"
nh.ui.widget{ place = "above_prompt",
  render = function() return {{first}} end,
  on_open = function() first = "opened first widget" end,
}
nh.ui.widget{ place = "above_prompt",
  render = function() return {{second}} end,
  on_open = function() second = "opened second widget" end,
}
`)
	h.waitPlugin(func() bool { return h.rowOf("second widget") >= 0 })
	w := h.a.cur
	for i, row := range h.a.rows(w) {
		if row.Text() == "first widget" {
			h.a.moveTo(w, i)
			break
		}
	}
	h.press("za")
	h.waitPlugin(func() bool { return h.rowOf("opened first widget") >= 0 })
	if h.rowOf("opened second widget") >= 0 {
		t.Fatalf("opening one widget opened its sibling:\n%s", h.screen())
	}
}

func TestLuaWidgetCloseUsesTheFocusedPane(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b api-tests", "<CR>", "<C-w>v", "<C-w>h")
	h.useLocalPlugin(`
local nh = require("neoharness")
nh.ui.widget{ place = "above_prompt",
  render = function(ctx) if ctx.focused then return {{"focused widget"}} end end,
  on_close = function() nh.ui.notify("closed focused widget") end,
}
nh.ui.widget{ place = "above_prompt",
  render = function(ctx) if not ctx.focused then return {{"other pane widget"}} end end,
  on_close = function() nh.ui.notify("closed other pane widget") end,
}
`)
	h.waitPlugin(func() bool { return h.rowOf("focused widget") >= 0 && h.rowOf("other pane widget") >= 0 })
	h.press("q")
	h.waitPlugin(func() bool { return h.a.notice == "closed focused widget" || h.a.notice == "closed other pane widget" })
	if h.a.notice != "closed focused widget" {
		t.Fatalf("close dispatched to the other pane: %q", h.a.notice)
	}
}

func TestLuaWidgetPickerRepaintsWithoutAKey(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.usePlugins("")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &pluginPrompt{title: "Plugin picker", done: make(chan *string, 1), ctx: ctx}
	h.a.draw()
	h.a.lastFrame = h.a.now().Add(-frameEvery)
	h.a.step(evPluginFrame{worker: h.a.plugins, prompt: p})
	h.see("Plugin picker")
	cancel()
	h.a.lastFrame = h.a.now().Add(-frameEvery)
	h.a.step(evPluginFrame{worker: h.a.plugins, promptClosed: p})
	if h.rowOf("Plugin picker") >= 0 {
		t.Fatal("the closed picker stayed on the screen")
	}
}

func TestLuaWidgetWaitsRespectTurnLifetime(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	h.useLocalPlugin(`
local nh = require("neoharness")
nh.action{ name = "delay", command = "delay", where = "tui", run = function()
  nh.ui.input{ title = "start after the reply" }
  local timer, err = nh.every(1, function() end, {life = "turn", side = "tui"})
  assert(not timer and err == "ended")
  nh.ui.notify("the turn has ended")
end }
nh.on("turn.start", function()
  nh.after(0, function()
    nh.ui.input{ title = "input for this turn" }
  end, {life = "turn", side = "tui"})
end)
`)
	v := h.a.sessions["api-tests"]
	v.Turn = "first"
	h.a.onView(v)
	h.press(":delay", "<CR>")
	h.waitPlugin(func() bool { return h.a.picker != nil && h.a.picker.title == "start after the reply" })
	v.Turn = ""
	h.a.onView(v)
	h.press("<CR>")
	h.waitPlugin(func() bool { return h.a.notice == "the turn has ended" })

	v.Turn = "second"
	h.a.onView(v)
	h.a.apply(model.Update{Kind: model.UpdatePluginEvent, PluginEvent: &model.PluginEvent{
		PluginTarget: model.PluginTarget{Project: v.Workspace, Session: v.Name, Turn: v.Turn},
		Name:         "turn.start",
	}})
	h.waitPlugin(func() bool { return h.a.picker != nil && h.a.picker.title == "input for this turn" })
	v.Turn = ""
	h.a.onView(v)
	h.waitPlugin(func() bool { return h.a.picker == nil && h.a.mode == modeNormal })
}

func TestBareFooterAndConfiguredPromptMarker(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b auth-refactor", "<CR>")
	h.a.runConfig(`neoharness.set("prompt.marker", "> ")`, "init.lua", false)
	h.a.apply(model.Update{Kind: model.UpdateEvent, Workspace: "demo", Session: "auth-refactor",
		Event: &model.Event{Kind: model.EventMessage, From: model.User, Text: "check alignment"}})
	h.a.draw()
	h.see("> check alignment")
	h.see("> write to auth-refactor")
	promptX, _ := h.at("> write to auth-refactor")
	sentX, _ := h.at("> check alignment")
	if promptX != sentX {
		t.Fatalf("prompt marker at %d, sent marker at %d", promptX, sentX)
	}
}

func TestOnlyTheSelectedPluginsRenderTheirState(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	v := h.a.sessions["api-tests"]
	v.Plugins = model.PluginState{
		"progress": {"estimate": json.RawMessage(`{"percent":45,"left":"run the tests"}`)},
		"todo":     {"list": json.RawMessage(`[{"id":"1","text":"wire the parser","state":"active"}]`)},
		"recap":    {"text": json.RawMessage(`"Parser added"`)},
	}
	v.Model, v.ContextWindow = "claude-opus-5", 100
	h.a.apply(model.Update{Kind: model.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.usePlugins("")
	h.waitPlugin(func() bool { return len(h.a.plugins.frames) > 0 })
	h.see(v.Name)
	for _, text := range []string{"45%", "wire the parser", "Parser added", "opus-5"} {
		if h.rowOf(text) >= 0 {
			t.Fatalf("bare screen shows %q:\n%s", text, h.screen())
		}
	}
	h.usePlugins(`neoharness.use("progress"); neoharness.use("todo"); neoharness.use("recap")`)
	h.waitPlugin(func() bool { return h.a.plugins.commands["recap"] != "" })
	h.press(":recap", "<CR>")
	h.waitPlugin(func() bool {
		return h.rowOf("45%") >= 0 && h.rowOf("wire the parser") >= 0 && h.rowOf("Parser added") >= 0
	})
}

func TestAStuckPluginRendererLeavesThePromptUsable(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins")
	if err := os.Mkdir(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "stuck.lua"), []byte(`
		neoharness.ui.widget{ place = "above_prompt", render = function()
			while true do end
		end }
	`), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "init.lua")
	if err := os.WriteFile(path, []byte(`neoharness.use("stuck")`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.loadConfig(path)
	defer h.a.plugins.close()
	h.a.draw()
	deadline := time.Now().Add(2 * time.Second)
	for len(h.a.plugins.reported) == 0 && time.Now().Before(deadline) {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		h.a.draw()
		time.Sleep(time.Millisecond)
	}
	h.see("plugin stuck")
	h.press("i", "still typing")
	h.see("still typing")
}
