package luaapi

import (
	"slices"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestReadUIGivesDefaultsFirstThenInit(t *testing.T) {
	ui := ReadUI("init.lua", `neoharness.o.leader = ","
neoharness.bind("<leader>t", ":help<CR>")
neoharness.bind("gx", "review")
neoharness.action{ name = "review", run = function() end }
neoharness.bind("gf", function() end)
neoharness.cmd(":ls")`)
	if ui.Error != "" {
		t.Fatal(ui.Error)
	}
	first, last := ui.Binds[0], ui.Binds[len(ui.Binds)-1]
	if first.From != protocol.BindDefaults || last.From != protocol.BindInit {
		t.Fatalf("defaults.lua's binds come first: %+v ... %+v", first, last)
	}
	byKey := map[string]protocol.PluginBind{}
	for _, b := range ui.Binds {
		byKey[b.Key] = b
	}
	if b := byKey["<leader>t"]; b.Leader != "," || b.Keys != ":help<CR>" {
		t.Errorf("a bind keeps the leader it was made with: %+v", b)
	}
	if b := byKey["gx"]; b.Action != "review" || b.Keys != "" {
		t.Errorf("a name that init.lua made is an action: %+v", b)
	}
	if b := byKey["gf"]; !strings.HasPrefix(b.Action, "init.bind.") {
		t.Errorf("a function is an action: %+v", b)
	}
	if !slices.Equal(ui.Cmds, []string{"ls"}) || ui.Options["leader"] != "," || ui.Options["chat_layout"] != "chronological" {
		t.Errorf("cmds %v, options %v", ui.Cmds, ui.Options)
	}
	if ui.Colors["Accent"]["ctermfg"] != 183.0 {
		t.Errorf("colors %v", ui.Colors["Accent"])
	}
}

func TestReadUIReportsALuaErrorAndKeepsTheDefaults(t *testing.T) {
	ui := ReadUI("init.lua", `neoharness.bind("gx", ":help<CR>")
error("boom")`)
	if !strings.Contains(ui.Error, "init.lua") || !strings.Contains(ui.Error, "boom") {
		t.Fatalf("error %q", ui.Error)
	}
	if len(ui.Binds) < 10 || ui.Binds[len(ui.Binds)-1].Key != "gx" {
		t.Fatalf("binds %d", len(ui.Binds))
	}
}
