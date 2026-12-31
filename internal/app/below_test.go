package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// TestMoreBelowShowsWhenNewWorkCameUnderYou: you read above, the session
// writes on; the row over the prompt says so until the end is in view.
func TestMoreBelowShowsWhenNewWorkCameUnderYou(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	for i := 0; i < 60; i++ {
		applyAll(h, protocol.Event{Kind: protocol.EventText, Text: "line " + strconv.Itoa(i)})
	}
	h.press("gg")
	h.a.draw()
	if strings.Contains(h.screen(), "more below") {
		t.Fatal("scrolling up with nothing new shows the sign")
	}
	h.s.SetSize(100, 30)
	h.a.draw()
	if strings.Contains(h.screen(), "more below") {
		t.Fatal("a resize alone shows the sign")
	}
	top := h.screen()
	applyAll(h, protocol.Event{Kind: protocol.EventText, Text: "the new reply"})
	h.see("↓ more below")
	if row := h.rowOf("↓ more below"); row != h.rowOf("▎ write to")-1 {
		t.Errorf("the sign is on row %d, prompt on %d:\n%s", row, h.rowOf("▎ write to"), h.screen())
	}
	// It moves nothing: the text you read stays where it was.
	if strings.Split(h.screen(), "\n")[2] != strings.Split(top, "\n")[2] {
		t.Error("the sign moved the text")
	}
	h.press("G")
	h.a.draw()
	if strings.Contains(h.screen(), "more below") {
		t.Fatal("the sign stays with the end in view")
	}
}
