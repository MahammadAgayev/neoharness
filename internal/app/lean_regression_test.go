package app

import (
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// emptyChat is a chat whose history does not come.
func emptyChat() *buffers.Chat {
	c := buffers.NewChat("demo", "main").Chat()
	c.StartHistory()
	return c
}

func TestYankInAnEmptyChat(t *testing.T) {
	for _, keys := range []string{"yy", "yiw", "yip", "yj", "vy", "viw", "<leader>y"} {
		t.Run(keys, func(t *testing.T) {
			h := start(t)
			h.openDemo()
			h.a.ed.cur.Buf.Content = emptyChat()
			h.press(keys)
		})
	}
}

func TestYankKeepsTrailingBlanksInACharacterSelection(t *testing.T) {
	h := start(t)
	h.openDemo()
	w := h.a.ed.cur
	for _, kind := range []buffers.BufKind{buffers.KindTool, buffers.KindSessions} {
		w.Buf.Kind = kind
		w.Buf.SetLines([]styled.Line{{Spans: []styled.Span{{Text: "ab   ", Style: h.a.th.Fg}}}})
		w.Top, w.Cur, w.Col, w.Follow = 0, 0, 3, false
		h.press("vy")
		if got := h.a.ed.reg.Text; got != " " {
			t.Fatalf("kind %v: visual yank captured %q", kind, got)
		}
		h.press("yy")
		if got := h.a.ed.reg.Text; got != "ab" {
			t.Fatalf("kind %v: whole-line yank captured %q", kind, got)
		}
	}
}

func TestDotNeverRepeatsSendingAPrompt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("ix", "<Esc>", "A deploy", "<CR>", "<Esc>", ".")
	if got := h.srv.sent; len(got) != 1 || got[0] != "main: x deploy" {
		t.Fatalf("sent %q, want just the original message", got)
	}
}

func TestVisualWordOnThePromptsLastBlank(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("itwo ", "<Esc>", "viwd")
	if got := h.prompt(); got != "two" {
		t.Fatalf("deleted more than the trailing blank: %q", got)
	}
}
