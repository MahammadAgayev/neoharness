package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
)

func TestTheAPIIsNeoharnessNotVim(t *testing.T) {
	h := start(t)
	h.a.runConfig(`assert(require("neoharness") == neoharness)`, "init.lua", false)
	if h.a.notice != "" {
		t.Fatalf("require(\"neoharness\") should be the neoharness table, got %q", h.a.notice)
	}
	h.a.runConfig(`vim.o.equalalways = false`, "init.lua", false)
	if h.a.notice == "" {
		t.Fatal("vim should not exist")
	}
}

func TestTUIAcceptsTheSetupCalls(t *testing.T) {
	h := start(t)
	h.a.runConfig(`require("neoharness.claude").setup({ model = "sonnet" })
require("neoharness.agents").setup({ claude = { model = "sonnet" } })`, "init.lua", false)
	if h.a.notice != "" {
		t.Fatalf("the TUI should accept setup calls, got %q", h.a.notice)
	}
}

// An init.lua of an older version still loads: its settings that are gone
// give one message, and do nothing.
func TestAnOldInitLuaLoadsWithOneMessage(t *testing.T) {
	src := `
require("neoharness").setup({ attention = "attention", focus_edit = "ask", todos = false })
require("neoharness.agents").setup({ claude = { remote_command = "claude" }, attention = { kind = "claude" } })
`
	path := filepath.Join(t.TempDir(), "init.lua")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := luaapi.ReadServerSettings(path); err != nil || s.Check() != nil || !s.NoTodos {
		t.Fatalf("settings = %+v, %v", s, err)
	}
	h := start(t)
	n := len(h.a.messages)
	h.a.loadConfig(path)
	if len(h.a.messages) != n+1 || !strings.Contains(h.a.notice, "no longer has attention, focus_edit, remote_command") {
		t.Fatalf("%d messages, the last %q", len(h.a.messages)-n, h.a.notice)
	}
}
