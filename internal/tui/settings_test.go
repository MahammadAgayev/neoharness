package tui

import (
	"testing"
)

func TestTheAPIIsNeoharnessNotVim(t *testing.T) {
	h := start(t)
	h.a.useInit(`assert(require("neoharness") == neoharness)`)
	if h.a.notice != "" {
		t.Fatalf("require(\"neoharness\") should be the neoharness table, got %q", h.a.notice)
	}
	h.a.useInit(`vim.o.equalalways = false`)
	if h.a.notice == "" {
		t.Fatal("vim should not exist")
	}
}

func TestTUIAcceptsTheSetupCalls(t *testing.T) {
	h := start(t)
	h.a.useInit(`require("neoharness.agents").setup({ claude = { model = "sonnet" } })`)
	if h.a.notice != "" {
		t.Fatalf("the TUI should accept setup calls, got %q", h.a.notice)
	}
}
