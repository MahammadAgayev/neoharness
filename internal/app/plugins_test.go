package app

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/lua"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// pluginServer is a server whose plugins answer calls with reply.
type pluginServer struct {
	*fakeClient
	calls chan serverapi.Call
	reply func(serverapi.Call) protocol.UIReply
}

func (p *pluginServer) Actions() ([]protocol.Action, error) { return nil, nil }
func (p *pluginServer) Do(c serverapi.Call) (json.RawMessage, error) {
	p.calls <- c
	return json.Marshal(p.reply(c))
}

// useConfig loads init.lua's src as the server would send it, over a server
// whose actions answer calls with reply.
func (h *neoharness) useConfig(src string, reply func(serverapi.Call) protocol.UIReply) *pluginServer {
	if reply == nil {
		reply = func(serverapi.Call) protocol.UIReply { return protocol.UIReply{} }
	}
	p := &pluginServer{h.srv, make(chan serverapi.Call, 16), reply}
	h.a.srv.Client = p
	h.a.useInit(src)
	return p
}

// useInit is what the server sends when init.lua is src: defaults.lua's
// binds and colors, and what src adds.
func (a *App) useInit(src string) { a.setPlugins(lua.ReadUI("init.lua", src)) }

func (f *fakeClient) Plugins() (protocol.PluginUI, error) {
	return lua.ReadUI("init.lua", ""), nil
}

// Tests opt into the Markdown renderer explicitly.
var markdownLua = func() string {
	b, err := os.ReadFile("../../neovim-plugins/lua/neoharness-markdown/view.lua")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

func (h *neoharness) usePlugins(ui protocol.PluginUI, reply func(serverapi.Call) protocol.UIReply) *pluginServer {
	if reply == nil {
		reply = func(serverapi.Call) protocol.UIReply { return protocol.UIReply{} }
	}
	p := &pluginServer{h.srv, make(chan serverapi.Call, 16), reply}
	h.a.srv.Client = p
	// The plugins' binds come after those of defaults.lua.
	all := lua.ReadUI("init.lua", "")
	all.Binds = append(all.Binds, ui.Binds...)
	ui.Binds, ui.Colors, ui.Options = all.Binds, all.Colors, all.Options
	h.a.setPlugins(ui)
	return p
}

func (h *neoharness) waitPlugin(ready func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		for h.a.s.Pending() {
			h.a.handle(h.a.s.Poll())
		}
		h.a.draw()
		time.Sleep(time.Millisecond)
	}
	if !ready() {
		h.t.Fatalf("no reply from the plugin:\n%s", h.screen())
	}
}

// call is the next call the TUI made.
func (p *pluginServer) call(t *testing.T) serverapi.Call {
	t.Helper()
	select {
	case c := <-p.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("the TUI called no action")
		return serverapi.Call{}
	}
}

func (h *neoharness) setWidgets(session string, widgets ...protocol.Widget) {
	h.a.apply(protocol.Update{Kind: protocol.UpdateWidgets, Workspace: "demo", Session: session, Widgets: widgets})
	h.a.draw()
}

func span(text, hl string) protocol.WidgetSpan { return protocol.WidgetSpan{Text: text, HL: hl} }

func recapWidget(text string) protocol.Widget {
	return protocol.Widget{ID: "recap.widget.1", Plugin: "recap", Place: "above_prompt", Close: "recap.widget.1.close",
		Rows: [][]protocol.WidgetSpan{{span("※ recap: "+text, "Fg3")}}}
}

var todoWidget = protocol.Widget{ID: "todo.widget.1", Plugin: "todo", Place: "above_prompt", Fold: true,
	Rows: [][]protocol.WidgetSpan{{span("0 of 2 · Write its test", "Fg")}, {span("● Write its test", "Run")}, {span("○ Ship", "Fg")}}}

// fullStatus is what the statusline plugin sends with full = true.
func fullStatus(v protocol.SessionView) []protocol.Widget {
	name := strings.NewReplacer("claude-", "", "[", " ", "]", "").Replace(v.Model)
	pct, hl := 0, "Done"
	if v.ContextWindow > 0 {
		pct = 100 * v.Context / v.ContextWindow
	}
	if pct >= 80 {
		hl = "Alert"
	}
	right := func(text, hl string, rank int) protocol.WidgetSpan {
		return protocol.WidgetSpan{Text: " · " + text, HL: hl, HLNC: "Fg3", Rank: rank}
	}
	return []protocol.Widget{{ID: "statusline.widget.1", Plugin: "statusline", Place: "statusline",
		Rows: [][]protocol.WidgetSpan{{{Text: v.Name, HL: "Fg", HLNC: "Fg2"}, {Text: "  %s ", Field: "glyph", HL: "Fg3"},
			{Field: "state", HL: "Fg3"}, {Text: " %s", Field: "elapsed", HL: "Fg3"}, {Text: "  %s", Field: "wake", HL: "Fg3"}}},
		Right: []protocol.WidgetSpan{right(v.Branch, "Run", 1), right(name, "Peer", 2), right(fmt.Sprintf("ctx %d%%", pct), hl, 4)}}}
}

func TestAPluginPromptAnswersTheActionThatAsked(t *testing.T) {
	h := start(t)
	h.openDemo()
	p := h.usePlugins(protocol.PluginUI{Commands: map[string]string{"choose": "choose"}}, func(c serverapi.Call) protocol.UIReply {
		switch {
		case c.Kind == "":
			return protocol.UIReply{Prompt: &protocol.UIPrompt{Token: "1", Title: "choose a color", Items: []protocol.UIChoice{{ID: "blue", Title: "Blue"}}}}
		case c.Name == "1":
			return protocol.UIReply{Effects: []protocol.UIEffect{{Notice: "chose blue"}},
				Prompt: &protocol.UIPrompt{Token: "2", Title: "enter a label", Input: true, Value: "cold"}}
		}
		return protocol.UIReply{Result: "done"}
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
	p := h.usePlugins(protocol.PluginUI{}, nil)
	h.press("<Esc>", "i", "typing")
	h.a.handle(evPluginReply{call: serverapi.Call{Name: "choose", Project: "demo"},
		reply: protocol.UIReply{Prompt: &protocol.UIPrompt{Token: "1", Title: "choose"}}})
	if h.a.picker != nil || h.a.ed.Mode != editor.ModeInsert {
		t.Fatal("a plugin's picker took the keys from the person")
	}
	if c := p.call(t); c.Kind != "answer" || len(c.Args) != 0 {
		t.Fatalf("the plugin should hear that nobody answered, got %+v", c)
	}
}

func TestAWidgetUpdatesInEveryModeWithoutMovingWhatYouTypeOrRead(t *testing.T) {
	for _, c := range []struct {
		name, key, draft string
		reading          bool
	}{
		{"insert", "i", "a draft", false},
		{"insert, scrolled up", "i", "a draft", true},
		{"command line", ":", "open x", false},
		{"command line, scrolled up", ":", "open x", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := start(t)
			h.openDemo()
			h.press("<Esc>", "<C-w>o")
			for i := range 80 {
				applyAll(h, protocol.Event{Kind: protocol.EventText, Text: fmt.Sprintf("line %d", i)})
			}
			h.a.draw()
			h.press(c.key, c.draft)
			w := h.a.ed.Cur
			if c.reading {
				w.Follow, w.Top, w.Cur, w.ChatCur = false, 20, 25, 25
				if w.InPrompt {
					w.Cur = 0
				}
				h.a.draw()
			}
			mode, top := h.a.ed.Mode, h.line(w.Rect.Y+editor.ChromeRows+2)
			x, y, visible := h.s.GetCursor()
			typed := h.rowOf(c.draft)
			if typed < 0 {
				t.Fatalf("the draft does not show:\n%s", h.screen())
			}
			draft := h.line(typed)
			steady := func(when string) {
				t.Helper()
				if nx, ny, nv := h.s.GetCursor(); nx != x || ny != y || nv != visible || h.line(typed) != draft || h.a.ed.Mode != mode {
					t.Fatalf("%s moved the cursor from %d,%d to %d,%d or changed the draft %q:\n%s", when, x, y, nx, ny, draft, h.screen())
				}
				if got := h.line(w.Rect.Y + editor.ChromeRows + 2); c.reading && got != top {
					t.Fatalf("%s moved the text being read from %q to %q", when, top, got)
				}
			}
			shows := func(text string) {
				t.Helper()
				found := false
				for _, row := range h.a.ed.Rows(w).All() {
					found = found || strings.Contains(row.Text(), text)
				}
				if !found || !c.reading && h.rowOf(text) < 0 {
					t.Fatalf("%q does not show:\n%s", text, h.screen())
				}
			}
			h.setWidgets("main", recapWidget("30%"))
			shows("30%")
			steady("a new widget")
			h.setWidgets("main", recapWidget(strings.Repeat("a long row that wraps ", 20)), recapWidget("60%"))
			shows("60%")
			steady("a taller widget")
			h.setWidgets("main")
			if h.rowOf("60%") >= 0 {
				t.Fatalf("the widget stays after it is gone:\n%s", h.screen())
			}
			steady("a widget that goes")
		})
	}
}

func TestAWidgetFoldOpensOnlyInItsPane(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.usePlugins(protocol.PluginUI{Binds: []protocol.PluginBind{{Key: "<leader>T", FT: "chat", Action: "ui.toggle_widget", Args: map[string]any{"plugin": "todo"}}}}, nil)
	h.press("<Esc>", "<C-w>o", "<C-w>v")
	h.setWidgets("main", todoWidget)
	if n := strings.Count(h.screen(), "▸ 0 of 2"); n != 2 || h.rowOf("○ Ship") >= 0 {
		t.Fatalf("%d closed folds:\n%s", n, h.screen())
	}
	h.press("<Space>", "T")
	if strings.Count(h.screen(), "▾ 0 of 2") != 1 || strings.Count(h.screen(), "○ Ship") != 1 {
		t.Fatalf("the fold should open in one pane:\n%s", h.screen())
	}
	for i, row := range h.a.ed.Rows(h.a.ed.Cur).All() {
		if strings.Contains(row.Text(), "○ Ship") {
			h.a.ed.MoveTo(h.a.ed.Cur, i)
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
	p := h.usePlugins(protocol.PluginUI{}, nil)
	h.press("<Esc>")
	one, two := todoWidget, todoWidget
	one.ID, one.Fold, one.Open = "a", false, "a.open"
	two.ID, two.Fold, two.Open, two.Rows = "b", false, "b.open", [][]protocol.WidgetSpan{{span("second", "Fg")}}
	h.setWidgets("main", one, two)
	for i, row := range h.a.ed.Rows(h.a.ed.Cur).All() {
		if row.Text() == "second" {
			h.a.ed.MoveTo(h.a.ed.Cur, i)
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
	p := h.usePlugins(protocol.PluginUI{}, nil)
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
	p := h.usePlugins(protocol.PluginUI{Back: true}, nil)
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
	h.a.apply(protocol.Update{Kind: protocol.UpdatePlugins, Plugins: &protocol.PluginUI{
		Commands: map[string]string{"old": "old"}, Highlights: map[string]map[string]any{"Mine": {"bold": true}}}})
	if !boldOf(*h.a.highlight("Mine")) || h.a.plugins.Commands["old"] == "" {
		t.Fatal("the plugins did not load")
	}
	h.a.apply(protocol.Update{Kind: protocol.UpdatePlugins, Plugins: &protocol.PluginUI{Error: "plugin new: broken"}})
	if h.a.highlight("Mine") != nil || h.a.notice != "plugin new: broken" {
		t.Fatalf("the old plugins stayed, or the error does not show: %q", h.a.notice)
	}
	h.press("<Esc>", ":old", "<CR>")
	if h.a.notice != "not a command: old" {
		t.Fatalf("an old command answered %q", h.a.notice)
	}
	h.a.apply(protocol.Update{Kind: protocol.UpdatePlugins, Plugins: &protocol.PluginUI{}})
	if h.a.notice != "the config loads again" {
		t.Fatalf("after the fix the notice is %q", h.a.notice)
	}
}

func TestAPluginViewFollowsItsWidget(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.usePlugins(protocol.PluginUI{Views: map[string]string{"todo": "todo"}}, nil)
	view := todoWidget
	view.Place = "view:todo"
	h.setWidgets("main", view)
	h.press("<Esc>", ":todo", "<CR>")
	if h.a.ed.Cur.Buf.Kind != buffers.KindPlugin {
		t.Fatalf("buffer kind %v", h.a.ed.Cur.Buf.Kind)
	}
	h.see("● Write its test")
	view.Rows = [][]protocol.WidgetSpan{{span("✓ Write its test", "Fg")}}
	h.setWidgets("main", view)
	h.see("✓ Write its test")
}

func TestBareFooterAndConfiguredPromptMarker(t *testing.T) {
	h := start(t)
	defer h.s.Fini()
	h.openDemo()
	h.press(":b auth-refactor", "<CR>")
	h.a.useInit(`neoharness.set("prompt.marker", "> ")`)
	h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "auth-refactor",
		Event: &protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "check alignment"}})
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
		h.a.setPlugins(protocol.PluginUI{Renderers: map[string]string{"markdown": src}})
		h.a.draw()
		return h.screen()
	}
	if got := set(markdownLua); strings.Contains(got, "**bold**") || !strings.Contains(got, "bold") {
		t.Fatalf("the document is not drawn:\n%s", got)
	}
	if got := set(`return { ft = "markdown", marks = function() error("oops") end }`); !strings.Contains(got, "**bold**") || !strings.Contains(h.a.ed.Cur.Buf.Edit().Meta(), "shown as source: renderer:1: oops") {
		t.Fatalf("a renderer that fails gave:\n%s", got)
	}
	if got := set(""); !strings.Contains(got, "**bold**") || strings.Contains(got, "shown as source") {
		t.Fatalf("no renderer gave:\n%s", got)
	}
}

// The TUI knows the lines of a plugin's buffer, not what they are about.
func TestAPluginOpensABufferAndItsLinesOpen(t *testing.T) {
	h := start(t)
	h.openDemo()
	buf := &protocol.UIBuffer{Name: "spend", Title: "what it cost", Lines: []protocol.UILine{
		{Spans: []protocol.WidgetSpan{{Text: "api-tests  $12.50", HL: "Fg", Bold: true}}, Enter: &protocol.UIEffect{Cmd: "b api-tests"}},
		{Spans: []protocol.WidgetSpan{{Text: "   "}, {Text: "   %s deploy", Field: "glyph", HL: "Wait"}}, State: protocol.StateWaiting},
		{Spans: []protocol.WidgetSpan{{Text: strings.Repeat("long ", 40)}}, Enter: &protocol.UIEffect{Notice: "the long row"}},
	}}
	p := h.usePlugins(protocol.PluginUI{Commands: map[string]string{"spend": "spend", "sessions all": "all"}},
		func(serverapi.Call) protocol.UIReply {
			return protocol.UIReply{Effects: []protocol.UIEffect{{Buffer: buf}}}
		})
	shown := func() bool { return h.a.ed.Cur.Buf.Kind == buffers.KindPlugin }
	h.press("<Esc>", ":spend", "<CR>")
	h.waitPlugin(shown)
	p.call(t)
	h.see("what it cost")
	h.see("       ◆ deploy") // the margin and the row's own spaces
	h.press("j", "<CR>")     // a row with nothing to open
	if !shown() {
		t.Fatalf("<CR> on a plain row left the buffer for %q", h.a.ed.Cur.Buf.Name)
	}
	h.press("j", "j", "<CR>") // the second line of the row that wraps
	if h.a.notice != "the long row" {
		t.Errorf("notice = %q", h.a.notice)
	}
	h.press("g", "g", "<CR>")
	if h.a.ed.Cur.Buf.Session != "api-tests" {
		t.Fatalf("<CR> opened %q, want api-tests", h.a.ed.Cur.Buf.Name)
	}
	// A plugin can add a word to a command of the TUI, which keeps its own.
	h.press(":sessions all", "<CR>")
	h.waitPlugin(shown)
	if c := p.call(t); c.Name != "all" {
		t.Errorf(":sessions all ran %q", c.Name)
	}
	h.press(":sessions", "<CR>")
	if h.a.ed.Cur.Buf.Kind != buffers.KindSessions {
		t.Errorf(":sessions opened %q", h.a.ed.Cur.Buf.Name)
	}
	h.press(":sessions al<Tab>")
	if got := string(h.a.cmd.Text); got != "sessions all" {
		t.Errorf("<Tab> gave %q", got)
	}
}
