package app

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestAKeyThatIsNoCharacterCancelsWhatWaitsForOne(t *testing.T) {
	for _, first := range []string{"r", "f", "m", "q", "@", "di"} {
		h, ed := srcEdit(t, "alpha beta")
		h.press(first, "<Esc>")
		if h.a.ed.Keys.Waiting != nil || h.a.ed.Keys.RecordInto != 0 {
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
	for _, keys := range [][]string{{"f"}, {"T"}, {"m"}, {"q"}, {"@"}, {"d"}, {"2", "d", "3"}, {"d", "f"}, {"2", "d", "3", "f"}, {"3", "f"}, {"v", "i"}} {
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

func TestAMapThatStartsWithAnOperatorRunsAtOnce(t *testing.T) {
	h, ed := srcEdit(t, "alpha beta gamma")
	h.a.useInit(`neoharness.bind("ca", "x")`)
	h.press("/alpha", "<CR>", "0", "ca")
	if got := string(ed.Src[2]); got != "lpha beta gamma" {
		t.Fatalf("ca = %q, want its map to run with no wait", got)
	}
	h.press("cw", "one", "<Esc>")
	if got := string(ed.Src[2]); got != "one beta gamma" {
		t.Fatalf("cw = %q, want c to take a motion beside the map ca", got)
	}
	h.press("0", "c")
	h.a.handle(evKeyTimeout{h.a.ed.Keys.PendSeq})
	h.press("w", "two", "<Esc>")
	if got := string(ed.Src[2]); got != "two beta gamma" {
		t.Fatalf("c, a wait, then w = %q, want c to go on waiting", got)
	}
}

func TestAClickDropsAnOperatorThatWaits(t *testing.T) {
	h, ed := srcEdit(t, "alpha beta gamma")
	h.a.draw()
	w := h.a.ed.Cur
	h.press("d")
	h.a.mouse(tcell.NewEventMouse(w.Rect.X+8, w.Rect.Y+w.Cur-w.Top, tcell.Button1, tcell.ModNone))
	h.a.mouse(tcell.NewEventMouse(w.Rect.X+8, w.Rect.Y+w.Cur-w.Top, tcell.ButtonNone, tcell.ModNone))
	h.press("w")
	if got := string(ed.Src[2]); got != "alpha beta gamma" {
		t.Fatalf("d, a click, then w = %q, want no change", got)
	}
}
