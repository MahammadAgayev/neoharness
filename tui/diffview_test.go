package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repo makes a git repository with one commit of a.go, 30 numbered lines,
// isolated from the person's git config.
func repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
	} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	write(t, dir, "a.go", numbered(30))
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
		if _, err := git(dir, "", args...); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("line " + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + "\n")
	}
	return b.String()
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// edit replaces line n (1-based) of a.go.
func edit(t *testing.T, dir string, repl map[int]string) {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "a.go"))
	ls := strings.Split(string(b), "\n")
	for n, s := range repl {
		ls[n-1] = s
	}
	write(t, dir, "a.go", strings.Join(ls, "\n"))
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, "", args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func startIn(t *testing.T, dir string) *neoharness {
	h := start(t)
	h.openDemo()
	h.a.dir = dir
	h.press(":diff", "<CR>")
	return h
}

// cursorTo puts the cursor on the first line with text.
func (h *neoharness) cursorTo(text string) {
	h.t.Helper()
	for i, l := range h.a.rows(h.a.cur) {
		if strings.Contains(l.Text(), text) {
			h.a.cur.Cur = i
			h.a.draw()
			return
		}
	}
	h.t.Fatalf("no line %q:\n%s", text, h.screen())
}

func TestDiffShowsTheWorkTreeInline(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "line changed here"})
	write(t, dir, "new.txt", "brand new\n")
	h := startIn(t, dir)
	h.see("head main")
	h.see("Unstaged (1)")
	h.see("M a.go  +1  −1")
	h.see("@@ -1,6 +1,6 @@")
	h.see("3 +line changed here")
	h.see("Untracked (1)")
	h.see("? new.txt  +1")
	h.see("+brand new")
}
