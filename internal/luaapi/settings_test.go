package luaapi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServerSettingsDefaultToOpenCode(t *testing.T) {
	s, err := ReadServerSettings(filepath.Join(t.TempDir(), "init.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	a := s.Agents[s.Agent]
	if s.AutoCompact != 90 || s.Agent != "opencode" || s.Kind("opencode") != "opencode" || a.Model != "" || a.Permissions != "allow" || a.ContextWindow != 400000 || s.TextWidth != 0 || s.FirstSession != "builder" ||
		!slices.Equal(a.Command, []string{"opencode"}) {
		t.Fatalf("settings = %+v", s)
	}
	if c, ok := s.Agents["claude"]; !ok || s.Kind("claude") != "claude" || c.Model != "claude-opus-5-5[1m]" || c.Effort != "" || c.ContextWindow != 400000 ||
		!slices.Equal(c.Command, []string{"claude"}) {
		t.Fatalf("claude = %+v, %v", c, ok)
	}
}

func TestInitLuaSetupChangesOnlyItsKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	src := `
neoharness.o.leader = ","
neoharness.bind("Q", ":help<CR>")
neoharness.cmd("workspace demo")
require("neoharness").setup({ textwidth = 90 })
require("neoharness.agents").setup({ claude = { command = "authwrap agent run claude", model = "sonnet", effort = "high" } })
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
require("neoharness").setup({ auto_compact = 0, textwidth = 100 })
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
require("neoharness").setup({ agent = "fast" })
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
	a := s.Agents[s.Agent]
	if s.Agent != "fast" || s.Kind("fast") != "claude" || a.Model != "sonnet" || a.Command != nil {
		t.Fatalf("selected = %+v", a)
	}
	if s.Agents["claude"].Model != "claude-opus-5-5[1m]" {
		t.Fatalf("the default agent changed: %+v", s.Agents["claude"])
	}
}

func TestUnknownAgentIsAnError(t *testing.T) {
	s := ServerSettings{Agent: "codex", Agents: map[string]AgentSettings{"claude": {}}}
	if err := s.Check(); err == nil {
		t.Error("want an error for an agent that is not set up")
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

func TestInitLuaNamesTheFirstSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	for name, ok := range map[string]bool{"chat": true, "": false, "My Chat": false} {
		src := `require("neoharness").setup({ first_session = "` + name + `" })`
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := ReadServerSettings(path)
		if err != nil || s.FirstSession != name {
			t.Fatalf("first_session = %q, %v; want %q", s.FirstSession, err, name)
		}
		if err := s.Check(); (err == nil) != ok {
			t.Errorf("Check of %q = %v", name, err)
		}
	}
}
