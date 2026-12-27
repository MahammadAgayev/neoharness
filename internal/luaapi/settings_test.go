package luaapi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServerSettingsDefaultToOpus(t *testing.T) {
	s, err := ReadServerSettings(filepath.Join(t.TempDir(), "init.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	a := s.Agents[s.Sessions]
	if s.AutoCompact != 90 || s.Sessions != "claude" || s.Kind("claude") != "claude" || a.Model != "claude-opus-5-5[1m]" || a.Effort != "" || a.ContextWindow != 400000 || s.TextWidth != 0 ||
		!slices.Equal(a.Command, []string{"claude"}) {
		t.Fatalf("settings = %+v", s)
	}
	if oc, ok := s.Agents["opencode"]; !ok || s.Kind("opencode") != "opencode" || oc.Model != "" || oc.Permissions != "allow" || oc.ContextWindow != 400000 {
		t.Fatalf("opencode = %+v, %v", oc, ok)
	}
}

func TestInitLuaSetupChangesOnlyItsKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	src := `
neoharness.o.leader = ","
neoharness.keymap.set("n", "Q", ":help<CR>")
neoharness.cmd("workspace demo")
require("neoharness").setup({ textwidth = 90 })
require("neoharness.claude").setup({ command = "authwrap agent run claude", model = "sonnet", effort = "high" })
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadServerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	a := s.Agents["claude"]
	if s.TextWidth != 90 || a.Model != "sonnet" || a.Effort != "high" ||
		!slices.Equal(a.Command, []string{"authwrap", "agent", "run", "claude"}) {
		t.Fatalf("settings = %+v", s)
	}
}

func TestInitLuaSetsAutoCompactAndTextwidth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	src := `
require("neoharness").setup({ auto_compact = 0, todos = false, progress = "off", textwidth = 100 })
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadServerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.AutoCompact != 0 || s.TextWidth != 100 {
		t.Fatalf("settings = %+v", s)
	}
	s.AutoCompact = 101
	if err := s.Check(); err == nil {
		t.Fatal("auto_compact is a percent")
	}
}

func TestInitLuaAddsAndSelectsAnAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	src := `
require("neoharness.agents").setup({ fast = { kind = "claude", model = "sonnet" } })
require("neoharness").setup({ threads = "fast" })
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadServerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	a := s.Agents[s.Sessions]
	if s.Sessions != "fast" || s.Kind("fast") != "claude" || a.Model != "sonnet" || a.Command != nil {
		t.Fatalf("selected = %+v", a)
	}
	if s.Agents["claude"].Model != "claude-opus-5-5[1m]" {
		t.Fatalf("the default agent changed: %+v", s.Agents["claude"])
	}
}

func TestUnknownAgentIsAnError(t *testing.T) {
	s := ServerSettings{Sessions: "codex", Agents: map[string]AgentSettings{"claude": {}}}
	if err := s.Check(); err == nil {
		t.Error("want an error for an agent that is not set up")
	}
}

// An init.lua from when there was a coordinator still loads. Its agent runs
// the sessions only when they name none, as it did then.
func TestAnOldCoordinatorSettingIsTheSessionsFallback(t *testing.T) {
	for _, c := range []struct{ setup, want string }{
		{`coordinator = "opencode", reopen_compact = "ask"`, "claude"},
		{`coordinator = "opencode", sessions = ""`, "opencode"},
		{`sessions = ""`, "claude"},
	} {
		path := filepath.Join(t.TempDir(), "init.lua")
		if err := os.WriteFile(path, []byte(`require("neoharness").setup({ `+c.setup+` })`), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := ReadServerSettings(path)
		if err != nil || s.Check() != nil || s.Sessions != c.want {
			t.Errorf("%s: sessions = %q, %v; want %q", c.setup, s.Sessions, err, c.want)
		}
	}
}

func TestAgentPermissionsSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	if err := os.WriteFile(path, []byte(`require("neoharness.agents").setup({ oc = { kind = "opencode", permissions = "allow" } })`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadServerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Agents["oc"].Permissions; got != "allow" {
		t.Fatalf("permissions = %q", got)
	}
}
