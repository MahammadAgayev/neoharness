package tui

import "testing"

func TestAKeyThatIsNoCharacterCancelsWhatWaitsForOne(t *testing.T) {
	for _, first := range []string{"r", "f", "m", "q", "@", "di"} {
		h, ed := srcEdit(t, "alpha beta")
		h.press(first, "<Esc>")
		if h.a.waiting != nil || h.a.recordInto != 0 {
			t.Fatalf("%s <Esc> still waits", first)
		}
		h.press("x")
		if got := ed.Text(); got != "# D\n\nlpha beta\n" {
			t.Errorf("%s <Esc> x = %q, want x to delete one rune", first, got)
		}
	}
}
