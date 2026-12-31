package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestAVisibleFileReloadsAtTheSameSourcePosition(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	write(t, dir, "notes.md", "first\nsecond\nthird")
	h := start(t)
	h.press(":e "+path, "<CR>", "j", "l")
	write(t, dir, "notes.md", "changed first\nsecond\nthird")
	h.a.checkFiles()
	w := h.a.ed.Cur
	if got := h.a.ed.PosAt(w, w.Cur, w.Col); got != (buffers.Pos{Line: 1, Off: 1}) {
		t.Fatalf("cursor moved to %+v", got)
	}
	if got := w.Buf.Edit().Text(); !strings.HasPrefix(got, "changed first") {
		t.Fatalf("buffer kept stale text: %q", got)
	}
	h.press("A!", "<Esc>")
	write(t, dir, "notes.md", "the file changed again")
	h.a.checkFiles()
	n := len(h.a.messages)
	h.a.checkFiles()
	if !strings.Contains(h.a.notice, "changed on disk") || len(h.a.messages) != n || w.Buf.Edit().Text() != "changed first\nsecond!\nthird" {
		t.Fatalf("dirty file: text %q, notice %q, messages %d -> %d", w.Buf.Edit().Text(), h.a.notice, n, len(h.a.messages))
	}
}

func TestFileCompletionAndMarkdownFiletype(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "my notes.md", "first\nsecond")
	h := start(t)
	h.a.dir = dir
	for i := range h.a.srv.workspaces {
		if h.a.srv.workspaces[i].Name == h.a.srv.workspace {
			h.a.srv.workspaces[i].Pin = dir
		}
	}
	h.a.useInit(`neoharness.bind("gz", ":help<CR>", { ft = "file" })`)
	h.press(":e my n", "<Tab>", "<CR>")
	if b := h.a.ed.Cur.Buf; b.Kind != buffers.KindFile || editor.BufFT(b) != "markdown" || b.Edit().Name != "my notes.md" {
		t.Fatalf("completed file: %s (%v)", b.Name, b.Kind)
	}
	h.press("gz")
	if h.a.ed.Cur.Buf.Kind != buffers.KindHelp {
		t.Fatal("a file mapping should also work in the Markdown file")
	}
}

func TestMarkdownPathInChatOpensAtItsLine(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "notes.md", "# First\n\nsecond")
	for _, key := range []string{"gf", "<CR>"} {
		t.Run(key, func(t *testing.T) {
			h := start(t)
			h.openDemo()
			for i := range h.a.srv.workspaces {
				h.a.srv.workspaces[i].Pin = dir
			}
			w := h.a.ed.Cur
			w.Buf.Content = emptyChat()
			w.Buf.Chat().AddEvent(protocol.Event{Kind: protocol.EventText, Text: "notes.md:3"})
			w.Top, w.Cur, w.Col, w.Follow = 0, 0, 2, false
			h.press(key)
			e := h.a.ed.Cur.Buf.Edit()
			if e == nil || e.Path() == "" || e.Line != 2 {
				t.Fatalf("file and line not opened: %v", h.a.ed.Cur.Buf.Name)
			}
		})
	}
}
