package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEditAFileThroughASymlinkPreservesItsFormat(t *testing.T) {
	h := start(t)
	h.openDemo()
	dir := t.TempDir()
	path := filepath.Join(dir, "plain text.txt")
	link := filepath.Join(dir, "link.txt")
	if err := os.WriteFile(path, []byte("one\r\ntwo"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	h.press(":e "+link, "<CR>", "G", "A!", "<Esc>", ":w", "<CR>")
	if got, err := os.ReadFile(path); err != nil || string(got) != "one\r\ntwo!" {
		t.Fatalf("saved %q, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("file mode: %v, %v", info, err)
	}
	if _, err := os.Readlink(link); err != nil {
		t.Fatal(err)
	}
}

func TestWriteAFileThatChangedShowsDiskDiff(t *testing.T) {
	h := start(t)
	h.openDemo()
	path := filepath.Join(t.TempDir(), "new.md")
	h.press(":e "+path, "<CR>", "imine", "<Esc>")
	if err := os.WriteFile(path, []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.press(":w", "<CR>")
	if h.a.ed.cur.Buf.Edit() == nil || !h.a.ed.cur.Buf.Edit().InDiff() {
		t.Fatal("write should show a diff when another editor created the file")
	}
	h.press(":w!", "<CR>")
	if got, err := os.ReadFile(path); err != nil || string(got) != "mine" {
		t.Fatalf("force write saved %q, %v", got, err)
	}
}
