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
	for _, c := range []struct {
		init, want, wantErr string
	}{
		{"", "cost cost all progress recap sessions all", ""},
		{`neoharness.use("recap", false)`, "cost cost all progress sessions all", ""},
		{`neoharness.plugins.clear()`, "sessions all", ""},
		{`neoharness.use("projects", false); neoharness.use("cost", false)`, "progress recap sessions all", ""},
		{`neoharness.plugins.clear(); neoharness.use("recap")`, "recap sessions all", ""},
		{`neoharness.use("todo")`, "cost cost all progress recap sessions all", "no todo.lua, and no built-in plugin of that name"},
	} {
		e, err := New(newFake(), testLogger(t), "", Source{DefaultsName, luaapi.Defaults}, Source{"init.lua", c.init})
		t.Cleanup(e.Close)
		if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: startup error = %v, want %q", c.init, err, c.wantErr)
		}
		ui := e.UI()
		names := append(slices.Collect(maps.Keys(ui.Commands)), slices.Collect(maps.Keys(ui.Views))...)
		slices.Sort(names)
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("%s: commands %q, want %q", c.init, got, c.want)
		}
		if _, ok := bindOf(ui, "<leader>T", ""); ok || strings.Contains(strings.Join(e.Prompts(), "\n"), "write a task list") {
			t.Errorf("%s: todo key or prompt loaded without a local plugin", c.init)
		}
		if len(ui.Renderers) != 0 {
			t.Errorf("a renderer shipped in the default setup: %v", slices.Sorted(maps.Keys(ui.Renderers)))
		}
	}
}
