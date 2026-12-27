package script

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
)

func TestPluginStartupCanBeClearedAndSelectedAgain(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		path := filepath.Join(dir, "plugins", name+".lua")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("default", `error("disabled plugin ran")`)
	write("chosen", `local opts = ...; assert(opts.value == 2); count = (count or 0) + 1`)
	write("broken", `error("broken plugin")`)
	write("off", `error("disabled plugin ran")`)
	write("reader", `neoharness.action{ name = "count", run = function() return count end }`)
	e, err := New(newFake(), testLogger(t), dir, Source{"defaults.lua", `neoharness.use("default")`}, Source{"init.lua", `
	  neoharness.plugins.clear()
	  neoharness.use("broken")
	  neoharness.use("chosen", {value = 1})
	  neoharness.use("chosen", {value = 2})
	  neoharness.use("reader")
	  neoharness.use("missing")
	  neoharness.use("off")
	  neoharness.use("off", false)
	`})
	t.Cleanup(e.Close)
	if err == nil || !strings.Contains(err.Error(), "plugin broken") || !strings.Contains(err.Error(), "plugin missing: no ") || strings.Contains(err.Error(), "disabled plugin ran") {
		t.Fatalf("startup error = %v", err)
	}
	if got, err := e.Call(Ctx{}, "count", nil); err != nil || got != 1.0 {
		t.Fatalf("chosen plugin ran %v times: %v", got, err)
	}
}

func TestInitLuaTurnsBuiltInPluginsOff(t *testing.T) {
	commands := func(init string) (string, bool) {
		t.Helper()
		e, err := New(newFake(), testLogger(t), "", Source{DefaultsName, luaapi.Defaults}, Source{"init.lua", init})
		t.Cleanup(e.Close)
		if err != nil {
			t.Fatal(err)
		}
		ui := e.UI()
		names := append(slices.Collect(maps.Keys(ui.Commands)), slices.Collect(maps.Keys(ui.Views))...)
		slices.Sort(names)
		_, todoKey := bindOf(ui, "<leader>T", "")
		if len(ui.Renderers) != 0 {
			t.Errorf("a renderer shipped in the default setup: %v", slices.Sorted(maps.Keys(ui.Renderers)))
		}
		return strings.Join(names, " "), todoKey
	}
	for _, c := range []struct {
		init, want string
		todoKey    bool
	}{
		{"", "progress recap todo", true},
		{`neoharness.use("todo", false)`, "progress recap", false},
		{`neoharness.plugins.clear()`, "", false},
		{`neoharness.plugins.clear(); neoharness.use("todo")`, "todo", true},
	} {
		if got, todoKey := commands(c.init); got != c.want || todoKey != c.todoKey {
			t.Errorf("%s: commands %q, <leader>T %v; want %q, %v", c.init, got, todoKey, c.want, c.todoKey)
		}
	}
}
