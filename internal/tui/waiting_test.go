package tui

import (
	"strings"
	"testing"
)

func TestAKeyThatIsNoCharacterCancelsWhatWaitsForOne(t *testing.T) {
	for _, first := range []string{"r", "f", "m", "q", "@", "di"} {
		h, ed := srcEdit(t, "alpha beta")
		h.press(first, "<Esc>")
		if h.a.keys.waiting != nil || h.a.keys.recordInto != 0 {
			t.Fatalf("%s <Esc> still waits", first)
		}
		h.press("x")
		if got := ed.Text(); got != "# D\n\nlpha beta\n" {
			t.Errorf("%s <Esc> x = %q, want x to delete one rune", first, got)
		}
	}
}

func TestAKeyThatWaitsForACharacterShows(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<Esc>")
	last := func() string {
		h.a.draw()
		rows := strings.Split(strings.TrimRight(h.screen(), "\n"), "\n")
		return rows[len(rows)-1]
	}
	for _, keys := range [][]string{{"f"}, {"T"}, {"m"}, {"q"}, {"@"}, {"d", "f"}, {"3", "f"}, {"v", "i"}} {
		idle := last()
		h.press(keys...)
		if want := strings.TrimPrefix(strings.Join(keys, ""), "v") + "  demo"; !strings.Contains(last(), want) {
			t.Errorf("%v shows %q, want %q", keys, last(), want)
		}
		h.press("<Esc>")
		if keys[0] == "v" {
			h.press("<Esc>")
		}
		if last() != idle {
			t.Errorf("after %v <Esc> the row is %q, want %q", keys, last(), idle)
		}
	}
}
