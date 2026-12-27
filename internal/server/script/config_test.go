package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

const testDefaults = `
neoharness.o.leader = " "
neoharness.o.equalalways = true
neoharness.bind("<leader>s", "ui.sessions")
neoharness.bind("s", "ui.stage", { ft = "diff", mode = { "n", "x" } })
neoharness.hl("Fg", { fg = "#ebe9f8", ctermfg = 255 })
`

func config(t *testing.T, f *fakeServer, init string) (*Engine, error) {
	t.Helper()
	e, err := New(f, testLogger(t), "", Source{DefaultsName, testDefaults}, Source{"init.lua", init})
	t.Cleanup(e.Close)
	return e, err
}

func bindOf(ui protocol.PluginUI, key, from string) (protocol.PluginBind, bool) {
	i := slices.IndexFunc(ui.Binds, func(b protocol.PluginBind) bool { return b.Key == key && b.From == from })
	if i < 0 {
		return protocol.PluginBind{}, false
	}
	return ui.Binds[i], true
}

func TestInitLuaGivesTheTUIItsBindsColorsAndOptionsAsData(t *testing.T) {
	e, err := config(t, newFake(), `
local nh = require("neoharness")
nh.o.leader = ","
nh.o.chat_layout = "turns"
nh.set("prompt.marker", "> ")
nh.bind("<leader>t", ":help<CR>")
nh.bind("Q", "<leader>s", { remap = true })
nh.bind("gt", function() nh.cmd("sessions") end)
nh.bind("<C-y>", "ui.yank", { mode = { "n", "i" } })
nh.keymap.set("n", "R", "<leader>s")
nh.unbind("s", { ft = "diff" })
nh.hl("Accent", { fg = "#ff0000", bold = true })
nh.cmd(":ls")
nh.bind("jk", "<Esc>", { mode = "c" })
`)
	if err != nil {
		t.Fatal(err)
	}
	ui := e.UI()
	if b, ok := bindOf(ui, "<leader>s", protocol.BindDefaults); !ok || b.Action != "ui.sessions" || b.Leader != "" {
		t.Fatalf("defaults.lua's bind: %+v %v", b, ok)
	}
	if b, ok := bindOf(ui, "<leader>t", protocol.BindInit); !ok || b.Keys != ":help<CR>" || b.Leader != "," {
		t.Fatalf("init.lua's bind takes the leader of the moment: %+v %v", b, ok)
	}
	if b, _ := bindOf(ui, "Q", protocol.BindInit); !b.Remap || b.Keys != "<leader>s" {
		t.Fatalf("a remap bind: %+v", b)
	}
	if b, _ := bindOf(ui, "gt", protocol.BindInit); !strings.HasPrefix(b.Action, "init.bind.") || b.Keys != "" {
		t.Fatalf("a function becomes an action of the server: %+v", b)
	}
	var yank []bool
	for _, b := range ui.Binds {
		if b.Key == "<C-y>" {
			yank = append(yank, b.Insert)
		}
	}
	if !slices.Equal(yank, []bool{false, true}) {
		t.Fatalf("a bind for Normal and Insert is two: %v", yank)
	}
	if b, _ := bindOf(ui, "R", protocol.BindInit); b.Keys != "<leader>s" || b.Action != "" {
		t.Fatalf("keymap.set takes keys: %+v", b)
	}
	if b, _ := bindOf(ui, "s", protocol.BindInit); !b.Remove || b.FT != "diff" {
		t.Fatalf("unbind: %+v", b)
	}
	if _, ok := bindOf(ui, "jk", protocol.BindInit); ok {
		t.Fatal("a Command-line bind cannot work")
	}
	if ui.Colors["Fg"]["ctermfg"] != 255.0 || ui.Colors["Accent"]["bold"] != true || len(ui.Highlights) != 0 {
		t.Fatalf("colors %v, plugin groups %v", ui.Colors, ui.Highlights)
	}
	if ui.Options["leader"] != "," || ui.Options["equalalways"] != true || ui.Options["chat_layout"] != "turns" || ui.Options["prompt_marker"] != "> " {
		t.Fatalf("options %v", ui.Options)
	}
	if !slices.Equal(ui.Cmds, []string{"ls"}) {
		t.Fatalf("commands %v", ui.Cmds)
	}
	notes := strings.Join(ui.Notes, "\n")
	for _, want := range []string{`only Normal, Visual and Insert maps work, not "c"`, "keymap.set is now neoharness.bind"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes %q should say %q", notes, want)
		}
	}
}

func TestAnOldInitLuaGivesOneNoteForTheSettingsThatAreGone(t *testing.T) {
	e, err := config(t, newFake(), `
require("neoharness").setup({ attention = "attention", focus_edit = "ask", todos = false })
require("neoharness.agents").setup({ claude = { remote_command = "claude" }, attention = { kind = "claude" } })
neoharness.notify("hello")
`)
	if err != nil {
		t.Fatal(err)
	}
	notes := e.UI().Notes
	if len(notes) != 2 || notes[0] != "hello" || !strings.Contains(notes[1], "no longer has attention, focus_edit, remote_command, todos") {
		t.Fatalf("notes %q", notes)
	}
}

func TestABrokenInitLuaLeavesTheDefaultBinds(t *testing.T) {
	e, err := config(t, newFake(), `neoharness.bind("gx", ":help<CR>")
neoharness.keymap.set(`)
	if err == nil || !strings.Contains(err.Error(), "init.lua") {
		t.Fatalf("the error should name init.lua: %v", err)
	}
	ui := e.UI()
	if _, ok := bindOf(ui, "<leader>s", protocol.BindDefaults); !ok {
		t.Fatal("the default binds stay")
	}
	if ui.Options["equalalways"] != true {
		t.Fatalf("so do the default options: %v", ui.Options)
	}
}

func TestAnActionForTheTUIRunsInTheServer(t *testing.T) {
	e, err := config(t, newFake(), `
local nh = require("neoharness")
nh.action{ name = "hello", where = "tui", args = { who = "string" },
  run = function(ctx, args) return "hi " .. args.who .. " in " .. ctx.project end }
nh.action{ name = "enc", where = "tui", run = function() return nh.json.encode({ a = 1 }) end }
nh.action{ name = "sys", where = "tui", run = function() nh.system({ "true" }) return "ran" end }
nh.action{ name = "via", where = "tui", run = function() return nh.call("hello", { who = "call" }) end }
nh.bind("gH", "hello", { args = { who = "you" } })
`)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]any{"hello": "hi you in demo", "enc": `{"a":1}`, "sys": "ran", "via": "hi call in demo"} {
		args := map[string]any{}
		if name == "hello" {
			args["who"] = "you"
		}
		if out, err := e.Call(Ctx{Project: "demo"}, name, args); err != nil || out != want {
			t.Errorf("%s gave %v, %v; want %v", name, out, err, want)
		}
	}
	if _, err := e.Call(Ctx{Project: "demo"}, "hello", nil); err == nil || !strings.Contains(err.Error(), "hello needs who") {
		t.Fatalf("a missing argument gave %v", err)
	}
	if b, _ := bindOf(e.UI(), "gH", protocol.BindInit); b.Action != "hello" || b.Args["who"] != "you" {
		t.Fatalf("gH should run hello with its args: %+v", b)
	}
	for _, a := range e.Actions() {
		if a.Name == "hello" && a.Where != "server" {
			t.Fatalf("hello is listed as running in %q", a.Where)
		}
	}
}

func TestUISelectAsksTheTUIAndCallsBack(t *testing.T) {
	e, err := config(t, newFake(), `neoharness.bind("gP", function()
  neoharness.ui.select({ "alpha", { label = "beta", detail = "b" } }, { prompt = "pick" }, function(item, i)
    neoharness.notify("chose " .. item.label .. " " .. i)
  end)
end)`)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := bindOf(e.UI(), "gP", protocol.BindInit)
	call := func(kind, name string, args map[string]any) protocol.UIReply {
		t.Helper()
		out, err := e.Call(Ctx{Project: "demo", Kind: kind, UI: true}, name, args)
		if err != nil {
			t.Fatal(err)
		}
		return out.(protocol.UIReply)
	}
	first := call("", b.Action, nil)
	if p := first.Prompt; p == nil || p.Title != "pick" || len(p.Items) != 2 || p.Items[1].Title != "beta" || p.Items[1].Detail != "b" {
		t.Fatalf("the picker: %+v", first)
	}
	second := call("answer", first.Prompt.Token, map[string]any{"value": first.Prompt.Items[1].ID})
	if len(second.Effects) != 1 || second.Effects[0].Action != "ui.notify" || second.Effects[0].Args["text"] != "chose beta 2" {
		t.Fatalf("after the answer: %+v", second)
	}
}

func TestABindToAFunctionAnswersWithWhatItAskedOfTheTUI(t *testing.T) {
	e, err := config(t, newFake(), `neoharness.bind("gz", function() neoharness.cmd("sessions"); neoharness.notify("done") end)`)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := bindOf(e.UI(), "gz", protocol.BindInit)
	out, err := e.Call(Ctx{Project: "demo", UI: true}, b.Action, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(protocol.UIReply).Effects
	if len(got) != 2 || got[0].Cmd != "sessions" || got[1].Action != "ui.notify" || got[1].Args["text"] != "done" {
		t.Fatalf("effects %+v", got)
	}
}
