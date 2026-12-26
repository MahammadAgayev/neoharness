package luaapi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHubSettingsDefaultToOpus(t *testing.T) {
	s, err := ReadServerSettings(filepath.Join(t.TempDir(), "init.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	a := s.Agents[s.Coordinator]
	if s.ReopenCompact != "ask" || s.CompactWarn != 80 || s.AutoCompact != 90 || s.Coordinator != "claude" || s.Sessions != "claude" || s.Kind("claude") != "claude" || a.Model != "claude-opus-5-5[1m]" || a.Effort != "" || a.ContextWindow != 400000 || s.NoTodos || s.TextWidth != 0 ||
		!slices.Equal(a.Command, []string{"claude"}) {
		t.Fatalf("settings = %+v", s)
	}
	if oc, ok := s.Agents["opencode"]; !ok || s.Kind("opencode") != "opencode" || oc.Model != "" || oc.Permissions != "allow" {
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

func TestInitLuaSetsReopenCompact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	src := `
neoharness.o.compactwarn = 70
require("neoharness").setup({ reopen_compact = "compact", auto_compact = 0, todos = false, progress = "off", textwidth = 100 })
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadServerSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.ReopenCompact != "compact" || s.CompactWarn != 70 || s.AutoCompact != 0 || !s.NoTodos || s.Progress != "off" || s.TextWidth != 100 {
		t.Fatalf("settings = %+v", s)
	}
	s.ReopenCompact = "sometimes"
	if err := s.Check(); err == nil {
		t.Fatal("reopen_compact takes compact, ask or off")
	}
	s.ReopenCompact, s.AutoCompact = "", 101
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
	if s.Coordinator != "claude" || s.Kind("fast") != "claude" || a.Model != "sonnet" || a.Command != nil {
		t.Fatalf("selected = %+v", a)
	}
	if s.Agents["claude"].Model != "claude-opus-5-5[1m]" {
		t.Fatalf("the default agent changed: %+v", s.Agents["claude"])
	}
}

func TestUnknownAgentIsAnError(t *testing.T) {
	for _, s := range []ServerSettings{
		{Coordinator: "codex", Agents: map[string]AgentSettings{"claude": {}}},
		{Coordinator: "claude", Sessions: "codex", Agents: map[string]AgentSettings{"claude": {}}},
	} {
		if err := s.Check(); err == nil {
			t.Errorf("%+v: want an error for an agent that is not set up", s)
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
