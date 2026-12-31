package app

import (
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestPromptTabsAndCursorAgree(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "a", "<Tab>", "bcd", "<Esc>", "x")
	if got := h.prompt(); got != "a\tbc" {
		t.Fatalf("deleted the wrong character: %q", got)
	}
}

func TestHInThePromptMovesOverACombiningMark(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("iaé\u0301x", "<Esc>", "h")
	w := h.a.ed.Cur
	if at := h.a.ed.PosAt(w, w.Cur, w.Col); at.Off != 1 {
		t.Fatalf("h should move from x to é́; position %+v", at)
	}
}

func TestEmptyInsertDoesNotDiscardRedo(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("ione two", "<Esc>", "0", "dw", "u", "i", "<Esc>", "<C-r>")
	if got := h.prompt(); got != "two" {
		t.Fatalf("redo should delete the first word: %q", got)
	}
}

func TestUndoAfterTakeBackClearsTheDraft(t *testing.T) {
	h := start(t)
	h.openDemo()
	chat := h.a.chat("main")
	chat.Chat().SetPending([]protocol.Event{{Kind: protocol.EventMessage, From: protocol.User, Text: "queued", At: time.Now()}})
	h.press("u", "u")
	if got := h.prompt(); got != "" || len(h.srv.sent) != 1 {
		t.Fatalf("undone draft: %q; server calls: %q", got, h.srv.sent)
	}
}
