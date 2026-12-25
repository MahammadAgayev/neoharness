package tui

import (
	"strings"
	"testing"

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
