package tui

import (
	"slices"
	"testing"
)

func TestLAndHMoveOverAWideCharacterAtOnce(t *testing.T) {
	h := editDemo(t, "日本 ab\n")
	h.press("0")
	col := h.a.cur.Col
	var cols []int
	for _, k := range []string{"l", "l", "l", "h", "h"} {
		h.press(k)
		cols = append(cols, h.a.cur.Col-col)
	}
	if want := []int{2, 4, 5, 4, 2}; !slices.Equal(cols, want) {
		t.Fatalf("l l l h h moved the cursor to columns %v after the first, want %v", cols, want)
	}
}
