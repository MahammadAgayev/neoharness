package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
)

// suspender records what the app asks of the terminal.
type suspender struct {
	tcell.Screen
	calls []string
}

func (s *suspender) Suspend() error { s.calls = append(s.calls, "suspend"); return nil }
func (s *suspender) Resume() error  { s.calls = append(s.calls, "resume"); return nil }

func TestAProgramRunsWithTheScreenPutAway(t *testing.T) {
	h := start(t)
	h.openDemo()
	sc := &suspender{Screen: h.a.s.Screen}
	h.a.s.Screen = sc
	h.a.dir = t.TempDir()
	var ran, in string
	h.a.runTTY = func(dir string, command ...string) error {
		ran, in = strings.Join(command, " "), dir
		sc.calls = append(sc.calls, "run")
		return nil
	}
	h.a.draw()
	h.a.aside("sh", "-c", "true")
	if strings.Join(sc.calls, " ") != "suspend run resume" || ran != "sh -c true" || in != h.a.dir {
		t.Fatalf("calls %v, ran %q in %q", sc.calls, ran, in)
	}
	if h.a.s.last != nil {
		t.Error("the screen is not drawn again in full after the program")
	}
}

func TestAMissingProgramSaysSo(t *testing.T) {
	h := start(t)
	h.openDemo()
	sc := &suspender{Screen: h.a.s.Screen}
	h.a.s.Screen = sc
	h.a.aside("neoharness-no-such-program")
	if len(sc.calls) != 0 || !strings.Contains(h.a.notice, "neoharness-no-such-program is not installed") {
		t.Fatalf("calls %v, notice %q", sc.calls, h.a.notice)
	}
}

func TestTheEditorOpensAtTheLine(t *testing.T) {
	h := start(t)
	h.openDemo()
	var ran string
	h.a.runTTY = func(dir string, command ...string) error { ran = strings.Join(command, " "); return nil }
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "sh -e")
	h.a.editAt("docs/plan.md", 12)
	if ran != "sh -e +12 docs/plan.md" {
		t.Fatalf("ran %q", ran)
	}
}

func TestGitRunsFugitiveInNeovim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake nvim is a shell script")
	}
	h := start(t)
	h.openDemo()
	var ran string
	h.a.runTTY = func(dir string, command ...string) error { ran = strings.Join(command, "|"); return nil }
	old := hasFugitive
	t.Cleanup(func() { hasFugitive = old })
	hasFugitive = func() bool { return true }
	t.Setenv("PATH", fakeNvim(t))
	h.press(":Git", "<CR>")
	if ran != "nvim|-c|Git|-c|only" {
		t.Fatalf(":Git ran %q", ran)
	}
	h.press(":Git blame server/server.go", "<CR>")
	if ran != "nvim|-c|Git blame server/server.go|-c|only" {
		t.Fatalf(":Git blame ran %q", ran)
	}
	hasFugitive = func() bool { return false }
	ran = ""
	h.press(":Git", "<CR>")
	if ran != "" || !strings.Contains(h.a.notice, "fugitive") {
		t.Fatalf("with no fugitive: ran %q, notice %q", ran, h.a.notice)
	}
	t.Setenv("PATH", t.TempDir())
	h.press(":Git", "<CR>")
	if ran != "" || !strings.Contains(h.a.notice, "nvim is not installed") {
		t.Fatalf("with no nvim: ran %q, notice %q", ran, h.a.notice)
	}
}

// fakeNvim is a PATH with an nvim in it.
func fakeNvim(t *testing.T) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nvim"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The server's updates go on while a program has the terminal, and tcell's
// queue drops what it cannot hold; the chat reads the server again after.
func TestUpdatesLostWhileAsideComeBack(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.runTTY = func(dir string, command ...string) error {
		h.srv.events[model.Coordinator] = append(h.srv.events[model.Coordinator],
			model.Event{Kind: model.EventText, Text: "written while you were in your editor"})
		return nil
	}
	h.a.aside("sh", "-c", "true")
	h.a.draw()
	h.see("written while you were in your editor")
}
