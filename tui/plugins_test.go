package tui

import (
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

func TestPluginWaitsForPickerAndInputWithoutHoldingLua(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	program := `
local nh = require("neoharness")
nh.action{ name = "choose", command = "choose", where = "tui", run = function()
  nh.after(0, function() nh.log("timer ran while waiting") end, {side = "tui"})
  local ok, choice = pcall(nh.ui.pick, { title = "choose a color", items = {{id="blue", title="Blue"}} })
  assert(ok and choice == "blue")
  local value = nh.ui.input{ title = "enter a label", value = "cold" }
  nh.ui.notify(choice .. " " .. value)
end }
`
	if err := os.WriteFile(filepath.Join(dir, "plugins", "choose.lua"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "init.lua")
	if err := os.WriteFile(path, []byte(`neoharness.use("choose")`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.loadConfig(path)
	p := h.a.plugins
	defer p.close()
	h.waitPlugin(func() bool { return p.commands["choose"] != "" })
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
		neoharness.ui.slot{ name = "above_prompt", render = function()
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
