package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
)

// pluginHub is a server whose plugins answer calls with reply.
type pluginHub struct {
	*fakeClient
	calls chan serverapi.Call
	reply func(serverapi.Call) model.UIReply
}

func (p *pluginHub) Actions() ([]model.Action, error) { return nil, nil }
func (p *pluginHub) Do(c serverapi.Call) (json.RawMessage, error) {
	p.calls <- c
	return json.Marshal(p.reply(c))
}

// useConfig loads init.lua's src as the server would send it, over a server
// whose actions answer calls with reply.
func (h *neoharness) useConfig(src string, reply func(serverapi.Call) model.UIReply) *pluginHub {
	if reply == nil {
		reply = func(serverapi.Call) model.UIReply { return model.UIReply{} }
	}
	p := &pluginHub{h.srv, make(chan serverapi.Call, 16), reply}
	h.a.c = p
	h.a.useInit(src)
	return p
}

// useInit is what the server sends when init.lua is src: defaults.lua's
// binds and colors, and what src adds.
func (a *App) useInit(src string) { a.setPlugins(luaapi.ReadUI("init.lua", src)) }

func (f *fakeClient) Plugins() (model.PluginUI, error) {
	ui := luaapi.ReadUI("init.lua", "")
	ui.Renderers = map[string]string{"markdown": markdownLua}
	return ui, nil
}

// markdownLua is the renderer used by these tests.
var markdownLua = func() string {
	b, err := os.ReadFile("../neovim-plugins/lua/neoharness-markdown/view.lua")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

func (h *neoharness) usePlugins(ui model.PluginUI, reply func(serverapi.Call) model.UIReply) *pluginHub {
	if reply == nil {
		reply = func(serverapi.Call) model.UIReply { return model.UIReply{} }
	}
	p := &pluginHub{h.srv, make(chan serverapi.Call, 16), reply}
	h.a.c = p
	// The plugins' binds come after those of defaults.lua.
	all := luaapi.ReadUI("init.lua", "")
	all.Binds = append(all.Binds, ui.Binds...)
	ui.Binds, ui.Colors, ui.Options = all.Binds, all.Colors, all.Options
	h.a.setPlugins(ui)
	return p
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
		h.t.Fatalf("no reply from the plugin:\n%s", h.screen())
	}
}

// call is the next call the TUI made.
func (p *pluginHub) call(t *testing.T) serverapi.Call {
	t.Helper()
	select {
	case c := <-p.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("the TUI called no action")
		return serverapi.Call{}
	}
}

func (h *neoharness) setWidgets(session string, widgets ...model.Widget) {
	h.a.apply(model.Update{Kind: model.UpdateWidgets, Workspace: "demo", Session: session, Widgets: widgets})
	h.a.draw()
}

func span(text, hl string) model.WidgetSpan { return model.WidgetSpan{Text: text, HL: hl} }

func recapWidget(text string) model.Widget {
	return model.Widget{ID: "recap.widget.1", Plugin: "recap", Place: "above_prompt", Close: "recap.widget.1.close",
		Rows: [][]model.WidgetSpan{{span("※ recap: "+text, "Fg3")}}}
}

var todoWidget = model.Widget{ID: "todo.widget.1", Plugin: "todo", Place: "above_prompt", Fold: true,
	Rows: [][]model.WidgetSpan{{span("0 of 2 · Write its test", "Fg")}, {span("● Write its test", "Run")}, {span("○ Ship", "Fg")}}}

// fullStatus is what the statusline plugin sends with full = true.
func fullStatus(v model.SessionView) []model.Widget {
	name := strings.NewReplacer("claude-", "", "[", " ", "]", "").Replace(v.Model)
	pct, hl := 0, "Done"
	if v.ContextWindow > 0 {
		pct = 100 * v.Context / v.ContextWindow
	}
	if pct >= 80 {
		hl = "Alert"
	}
	right := func(text, hl string, rank int) model.WidgetSpan {
		return model.WidgetSpan{Text: " · " + text, HL: hl, HLNC: "Fg3", Rank: rank}
	}
	return []model.Widget{{ID: "statusline.widget.1", Plugin: "statusline", Place: "statusline",
		Rows: [][]model.WidgetSpan{{{Text: v.Name, HL: "Fg", HLNC: "Fg2"}, {Text: "  %s ", Field: "glyph", HL: "Fg3"},
			{Field: "state", HL: "Fg3"}, {Text: " %s", Field: "elapsed", HL: "Fg3"}, {Text: "  %s", Field: "wake", HL: "Fg3"}}},
		Right: []model.WidgetSpan{right(v.Branch, "Run", 1), right(name, "Peer", 2), right(fmt.Sprintf("ctx %d%%", pct), hl, 4)}}}
}

func TestAPluginPromptAnswersTheActionThatAsked(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(model.PluginUI{Commands: map[string]string{"choose": "choose"}}, func(c serverapi.Call) model.UIReply {
		switch {
		case c.Kind == "":
			return model.UIReply{Prompt: &model.UIPrompt{Token: "1", Title: "choose a color", Items: []model.UIChoice{{ID: "blue", Title: "Blue"}}}}
		case c.Name == "1":
			return model.UIReply{Effects: []model.UIEffect{{Notice: "chose blue"}},
				Prompt: &model.UIPrompt{Token: "2", Title: "enter a label", Input: true, Value: "cold"}}
		}
		return model.UIReply{Result: "done"}
	})
	h.press("<Esc>", ":choose", "<CR>")
	h.waitPlugin(func() bool { return h.rowOf("choose a color") >= 0 })
	if c := p.call(t); c.Name != "choose" || !c.UI || c.Project != "demo" || c.Session != "main" {
		t.Fatalf("first call %+v", c)
	}
	h.press("<CR>")
	h.waitPlugin(func() bool { return h.rowOf("enter a label") >= 0 })
	if c := p.call(t); c.Kind != "answer" || c.Name != "1" || c.Args["value"] != "blue" {
		t.Fatalf("the pick was answered with %+v", c)
	}
	h.press("<Esc>")
	if c := p.call(t); c.Name != "2" || len(c.Args) != 0 {
		t.Fatalf("a closed input was answered with %+v", c)
	}
	h.waitPlugin(func() bool { return h.a.notice == "done" })
}

func TestAPluginPromptWaitsBehindWhatThePersonDoes(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(model.PluginUI{}, nil)
	h.press("<Esc>", "i", "typing")
	h.a.handle(evPluginReply{call: serverapi.Call{Name: "choose", Project: "demo"},
		reply: model.UIReply{Prompt: &model.UIPrompt{Token: "1", Title: "choose"}}})
	if h.a.picker != nil || h.a.mode != modeInsert {
		t.Fatal("a plugin's picker took the keys from the person")
	}
	if c := p.call(t); c.Kind != "answer" || len(c.Args) != 0 {
		t.Fatalf("the plugin should hear that nobody answered, got %+v", c)
	}
}

func TestAWidgetFoldOpensOnlyInItsPane(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.usePlugins(model.PluginUI{Binds: []model.PluginBind{{Key: "<leader>T", FT: "chat", Action: "ui.toggle_widget", Args: map[string]any{"plugin": "todo"}}}}, nil)
	h.press("<Esc>", "<C-w>o", "<C-w>v")
	h.setWidgets("main", todoWidget)
	if n := strings.Count(h.screen(), "▸ 0 of 2"); n != 2 || h.rowOf("○ Ship") >= 0 {
		t.Fatalf("%d closed folds:\n%s", n, h.screen())
	}
	h.press("<Space>", "T")
	if strings.Count(h.screen(), "▾ 0 of 2") != 1 || strings.Count(h.screen(), "○ Ship") != 1 {
		t.Fatalf("the fold should open in one pane:\n%s", h.screen())
	}
	for i, row := range h.a.rows(h.a.cur) {
		if strings.Contains(row.Text(), "○ Ship") {
			h.a.moveTo(h.a.cur, i)
		}
	}
	h.press("za")
	if h.rowOf("○ Ship") >= 0 {
		t.Fatalf("za on its rows should close it:\n%s", h.screen())
	}
}

func TestOpeningAWidgetCallsOnlyItsOwnAction(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(model.PluginUI{}, nil)
	h.press("<Esc>")
	one, two := todoWidget, todoWidget
	one.ID, one.Fold, one.Open = "a", false, "a.open"
	two.ID, two.Fold, two.Open, two.Rows = "b", false, "b.open", [][]model.WidgetSpan{{span("second", "Fg")}}
	h.setWidgets("main", one, two)
	for i, row := range h.a.rows(h.a.cur) {
		if row.Text() == "second" {
			h.a.moveTo(h.a.cur, i)
		}
	}
	h.press("za")
	if c := p.call(t); c.Name != "b.open" || len(p.calls) != 0 {
		t.Fatalf("called %+v and %d more", c, len(p.calls))
	}
}

func TestEscClosesAWidgetAtOnceAndTellsThePlugin(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(model.PluginUI{}, nil)
	h.press("<Esc>")
	for _, key := range []string{"<Esc>", "q"} {
		h.setWidgets("main", recapWidget("Cache added"))
		h.see("Cache added")
		h.press(key)
		if h.rowOf("Cache added") >= 0 {
			t.Fatalf("%s does not close the widget", key)
		}
		if c := p.call(t); c.Name != "recap.widget.1.close" || c.Session != "main" {
			t.Fatalf("closing called %+v", c)
		}
	}
	h.setWidgets("main", recapWidget("Cache added"))
	h.press("i", "go on", "<CR>", "<Esc>")
	if h.rowOf("Cache added") >= 0 {
		t.Fatal("the widget stays after a message to the session")
	}
}

func TestPluginsHearThatThePersonCameBack(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(model.PluginUI{Back: true}, nil)
	h.press("<Esc>")
	clock := time.Now()
	h.a.now = func() time.Time { return clock }
	away := func() {
		c := p.call(t)
		if c.Kind != "event" || c.Name != "ui.back" || c.Project != "demo" || c.Args["away"].(float64) < 120 {
			t.Fatalf("coming back called %+v", c)
		}
	}
	h.a.handle(tcell.NewEventFocus(false))
	clock = clock.Add(2 * time.Minute)
	h.a.handle(tcell.NewEventFocus(true))
	away()
	// A terminal with no focus events: the first key after a long pause.
	clock = clock.Add(2 * time.Minute)
	h.press("k")
	away()
}

func TestReloadedPluginsReplaceTheOldOnes(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.apply(model.Update{Kind: model.UpdatePlugins, Plugins: &model.PluginUI{
		Commands: map[string]string{"old": "old"}, Highlights: map[string]map[string]any{"Mine": {"bold": true}}}})
	if !boldOf(*h.a.highlight("Mine")) || h.a.plugins.Commands["old"] == "" {
		t.Fatal("the plugins did not load")
	}
	h.a.apply(model.Update{Kind: model.UpdatePlugins, Plugins: &model.PluginUI{Error: "plugin new: broken"}})
	if h.a.highlight("Mine") != nil || h.a.notice != "plugin new: broken" {
		t.Fatalf("the old plugins stayed, or the error does not show: %q", h.a.notice)
	}
	h.press("<Esc>", ":old", "<CR>")
	if h.a.notice != "not a command: old" {
		t.Fatalf("an old command answered %q", h.a.notice)
	}
}

func TestAPluginViewFollowsItsWidget(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.usePlugins(model.PluginUI{Views: map[string]string{"todo": "todo"}}, nil)
	view := todoWidget
	view.Place = "view:todo"
	h.setWidgets("main", view)
	h.press("<Esc>", ":todo", "<CR>")
	if h.a.cur.Buf.Kind != KindPlugin {
		t.Fatalf("buffer kind %v", h.a.cur.Buf.Kind)
	}
	h.see("● Write its test")
	view.Rows = [][]model.WidgetSpan{{span("✓ Write its test", "Fg")}}
	h.setWidgets("main", view)
	h.see("✓ Write its test")
}

func TestBareFooterAndConfiguredPromptMarker(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b auth-refactor", "<CR>")
	h.a.useInit(`neoharness.set("prompt.marker", "> ")`)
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

func TestADocumentShowsItsSourceWhenTheRendererFails(t *testing.T) {
	h := editDemo(t, "# Title\n\n**bold**\n")
	set := func(src string) string {
		h.a.setPlugins(model.PluginUI{Renderers: map[string]string{"markdown": src}})
		h.a.draw()
		return h.screen()
	}
	if got := set(markdownLua); strings.Contains(got, "**bold**") || !strings.Contains(got, "bold") {
		t.Fatalf("the document is not drawn:\n%s", got)
	}
	if got := set(`return { ft = "markdown", marks = function() error("oops") end }`); !strings.Contains(got, "**bold**") || !strings.Contains(h.a.cur.Buf.Edit.meta(), "shown as source: renderer:1: oops") {
		t.Fatalf("a renderer that fails gave:\n%s", got)
	}
	if got := set(""); !strings.Contains(got, "**bold**") || strings.Contains(got, "shown as source") {
		t.Fatalf("no renderer gave:\n%s", got)
	}
}
