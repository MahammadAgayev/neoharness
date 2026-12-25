package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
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
	// = folds a file's diff, and opens it again.
	h.cursorTo("M a.go")
	h.press("=")
	if strings.Contains(h.screen(), "line changed here") {
		t.Fatalf("= did not fold:\n%s", h.screen())
	}
	h.press("=")
	h.see("+line changed here")
}

func TestWordsThatChangedAreMarked(t *testing.T) {
	h := start(t)
	o, n, ok := h.a.wordDiff("return a + b", "return a - b")
	if !ok {
		t.Fatal("not marked")
	}
	var struck, under string
	for _, s := range o {
		if s.Style == h.a.th.DiffDelete.StrikeThrough(true) {
			struck += s.Text
		}
	}
	for _, s := range n {
		if s.Style == h.a.th.DiffText {
			under += s.Text
		}
	}
	if struck != "+" || under != "-" {
		t.Fatalf("struck %q, marked %q", struck, under)
	}
	if _, _, ok := h.a.wordDiff("completely different words", "zz yy"); ok {
		t.Fatal("lines with nothing in common are marked")
	}
}

func TestAnAgentsEditShowsWithoutMovingTheCursor(t *testing.T) {
	dir := repo(t)
	// z.go's diff is longer than the window, so it can scroll.
	write(t, dir, "z.go", "z\n")
	gitOut(t, dir, "add", "z.go")
	gitOut(t, dir, "commit", "-q", "-m", "z")
	write(t, dir, "z.go", "zz\n"+strings.Repeat("more\n", 60))
	h := startIn(t, dir)
	h.cursorTo("+zz")
	// Past scrolloff, so the window can keep the line where it is.
	h.press("1", "2", "j")
	want := h.a.line(h.a.cur).Text()
	row := h.a.cur.Cur - h.a.cur.Top
	// An agent edits a.go, which sorts above z.go.
	edit(t, dir, map[int]string{3: "agent edit"})
	h.a.apply(model.Update{Kind: model.UpdateEvent, Workspace: "demo", Thread: model.Coordinator,
		Event: &model.Event{Kind: model.EventToolDone, ID: "t1", Added: 1, Removed: 1}})
	has := func() bool {
		for _, l := range h.a.rows(h.a.cur) {
			if l.Text() == "+agent edit" {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(3 * time.Second)
	for !has() && time.Now().Before(deadline) {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		h.a.draw()
		time.Sleep(10 * time.Millisecond)
	}
	if !has() {
		t.Fatal("the agent's edit does not show")
	}
	if got := h.a.line(h.a.cur).Text(); got != want || h.a.line(h.a.cur).Item != "z.go" {
		t.Fatalf("cursor moved to %q", got)
	}
	if h.a.cur.Cur-h.a.cur.Top != row {
		t.Fatalf("the line moved on screen: row %d, was %d", h.a.cur.Cur-h.a.cur.Top, row)
	}
}
