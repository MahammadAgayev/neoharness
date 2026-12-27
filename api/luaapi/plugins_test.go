package luaapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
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

	l := lua.NewState()
	defer l.Close()
	Table(l, nil, func(string) lua.LGFunction { return Noop }, nil)
	p, err := newPlugins(l, dir, `return {{ name = "default", enabled = true }}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.DoString(`
	  neoharness.plugins.clear()
	  neoharness.use("broken")
	  neoharness.use("chosen", {value = 1})
	  neoharness.use("chosen", {value = 2})
	`); err != nil {
		t.Fatal(err)
	}
	err = p.Load(func(run func() error) error { return run() })
	if err == nil || !strings.Contains(err.Error(), "plugin broken") || strings.Contains(err.Error(), "disabled plugin ran") {
		t.Fatalf("startup error = %v", err)
	}
	if got := l.GetGlobal("count"); got != lua.LNumber(1) {
		t.Fatalf("chosen plugin ran %v times", got)
	}
}
