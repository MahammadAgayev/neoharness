package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAVisibleFileReloadsAtTheSameSourcePosition(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	write(t, dir, "notes.md", "first\nsecond\nthird")
	h := start(t)
	h.press(":e "+path, "<CR>", "j", "l")
	write(t, dir, "notes.md", "changed first\nsecond\nthird")
	h.a.checkFiles()
	w := h.a.cur
	if got := h.a.posAt(w, w.Cur, w.Col); got != (pos{1, 1}) {
		t.Fatalf("cursor moved to %+v", got)
	}
	if got := w.Buf.Edit.Text(); !strings.HasPrefix(got, "changed first") {
		t.Fatalf("buffer kept stale text: %q", got)
	}
	h.press("A!", "<Esc>")
	write(t, dir, "notes.md", "the file changed again")
	h.a.checkFiles()
	n := len(h.a.messages)
	h.a.checkFiles()
	if !strings.Contains(h.a.notice, "changed on disk") || len(h.a.messages) != n || w.Buf.Edit.Text() != "changed first\nsecond!\nthird" {
		t.Fatalf("dirty file: text %q, notice %q, messages %d -> %d", w.Buf.Edit.Text(), h.a.notice, n, len(h.a.messages))
	}
}

func TestFileCompletionAndMarkdownFiletype(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "my notes.md", "first\nsecond")
	h := start(t)
	h.a.dir = dir
	for i := range h.a.workspaces {
		if h.a.workspaces[i].Name == h.a.workspace {
			h.a.workspaces[i].Pin = dir
		}
	}
	h.a.useInit(`neoharness.bind("gz", ":help<CR>", { ft = "artifact" })`)
	h.press(":e my n", "<Tab>", "<CR>")
	if b := h.a.cur.Buf; b.Kind != KindFile || bufFT(b) != "markdown" || b.Edit.Name != "my notes.md" {
		t.Fatalf("completed file: %s (%v)", b.Name, b.Kind)
	}
	h.press("gz")
	if h.a.cur.Buf.Kind != KindHelp {
		t.Fatal("the artifact mapping should also work in the Markdown file")
	}
}

func TestFileValidation(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string][]byte{
		"binary":    {0},
		"invalid":   {0xff},
		"oversized": make([]byte, fileLimit+1),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readLocalFile(path); err == nil {
			t.Errorf("%s should be refused", name)
		}
	}
	if _, err := readLocalFile(dir); err == nil {
		t.Error("directory should be refused")
	}
}

func TestMarkdownPathInChatOpensAtItsLine(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "notes.md", "# First\n\nsecond")
	for _, key := range []string{"gf", "<CR>"} {
		t.Run(key, func(t *testing.T) {
			h := start(t)
			h.openDemo()
			w := h.a.cur
			w.Buf.SetLines([]Line{{Spans: []Span{{filepath.Join(dir, "notes.md") + ":3", h.a.th.Fg}}}})
			w.Top, w.Cur, w.Col, w.Follow = 0, 0, 2, false
			h.press(key)
			e := h.a.cur.Buf.Edit
			if e == nil || e.file == nil || e.Line != 2 {
				t.Fatalf("file and line not opened: %v", h.a.cur.Buf.Name)
			}
		})
	}
}
