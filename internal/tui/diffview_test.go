package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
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
	if strings.Contains(h.screen(), "@@") {
		t.Fatalf("a diff shows before = opens it:\n%s", h.screen())
	}
	// > on a section's heading opens each file in it.
	h.cursorTo("Unstaged (1)")
	h.press(">")
	h.cursorTo("Untracked (1)")
	h.press(">")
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
	// < closes it from a line of its diff, and the cursor goes to the file.
	h.cursorTo("+line changed here")
	h.press("<")
	if strings.Contains(h.screen(), "line changed here") {
		t.Fatalf("< did not close:\n%s", h.screen())
	}
	if l := h.a.line(h.a.cur); l.Item != "a.go" {
		t.Fatalf("cursor on %+v", l)
	}
}

// openDiffs opens each file's diff with >, as :diff starts with them closed.
func (h *neoharness) openDiffs() {
	h.t.Helper()
	for i := 0; i < len(h.a.cur.Buf.git.rows); i++ {
		if r := h.a.cur.Buf.git.rows[i]; r.file >= 0 && r.hunk < 0 {
			h.a.cur.Cur = i
			h.press(">")
		}
	}
}

func TestStageAndUnstageAFile(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "changed"})
	h := startIn(t, dir)
	h.cursorTo("M a.go")
	h.press("s")
	h.see("Staged (1)")
	if strings.Contains(h.screen(), "Unstaged") {
		t.Fatalf("still unstaged:\n%s", h.screen())
	}
	if out := gitOut(t, dir, "diff", "--cached", "--name-only"); out != "a.go\n" {
		t.Fatalf("staged %q", out)
	}
	h.cursorTo("M a.go")
	h.press("u")
	h.see("Unstaged (1)")
	if out := gitOut(t, dir, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("still staged %q", out)
	}
	// - toggles.
	h.cursorTo("M a.go")
	h.press("-")
	h.see("Staged (1)")
}

func TestStageOneHunk(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{2: "top change", 28: "bottom change"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+bottom change")
	h.press("s")
	staged := gitOut(t, dir, "diff", "--cached")
	if !strings.Contains(staged, "+bottom change") || strings.Contains(staged, "top change") {
		t.Fatalf("staged:\n%s", staged)
	}
	h.see("Unstaged (1)")
	h.see("Staged (1)")
	// The cursor stays on its row: on what came after the hunk that left.
	if h.a.cur.Cur >= len(h.a.cur.Buf.git.rows) {
		t.Fatal("cursor past the end")
	}
}

func TestStageSelectedLines(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{4: "first new", 5: "second new"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+first new")
	h.press("V", "s")
	if h.a.mode != modeNormal {
		t.Fatal("s ends Visual")
	}
	staged := gitOut(t, dir, "diff", "--cached")
	if !strings.Contains(staged, "+first new") || strings.Contains(staged, "second new") {
		t.Fatalf("staged:\n%s", staged)
	}
	// The removed lines were not selected: they stay in the index.
	if strings.Contains(staged, "\n-line") {
		t.Fatalf("staged a removal:\n%s", staged)
	}
	// And unstage the line again from the staged section.
	h.openDiffs()
	h.cursorTo("Staged")
	h.cursorTo("+first new")
	h.press("V", "u")
	if out := gitOut(t, dir, "diff", "--cached"); strings.Contains(out, "first new") {
		t.Fatalf("still staged:\n%s", out)
	}
}

func TestDiscardKeepsACopy(t *testing.T) {
	dir := repo(t)
	orig := numbered(30)
	edit(t, dir, map[int]string{3: "oops"})
	h := startIn(t, dir)
	h.cursorTo("M a.go")
	h.press("X")
	b, _ := os.ReadFile(filepath.Join(dir, "a.go"))
	if string(b) != orig {
		t.Fatalf("not discarded:\n%s", b)
	}
	if !strings.Contains(h.a.notice, "git apply ") {
		t.Fatalf("notice %q", h.a.notice)
	}
	p := strings.TrimSuffix(strings.TrimPrefix(h.a.notice, "discarded · git apply "), " brings it back")
	if _, err := git(dir, "", "apply", p); err != nil {
		t.Fatalf("the copy does not bring it back: %v", err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "a.go"))
	if !strings.Contains(string(b), "oops") {
		t.Fatal("not back")
	}
	// A new file is not deleted.
	write(t, dir, "n.txt", "x\n")
	h.press(":diff", "<CR>")
	h.cursorTo("? n.txt")
	h.press("X")
	if _, err := os.Stat(filepath.Join(dir, "n.txt")); err != nil {
		t.Fatal("X deleted a new file")
	}
}

func TestTheKeysAreOnlyInTheDiff(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "changed"})
	h := startIn(t, dir)
	h.press("<C-o>")
	if h.a.cur.Buf.Kind != KindChat {
		t.Fatalf("back in %v", h.a.cur.Buf.Kind)
	}
	h.press("s", "u", "X")
	if out := gitOut(t, dir, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("s in a chat staged %q", out)
	}
	if strings.Contains(h.a.notice, "not in :diff") {
		t.Fatalf("a diff key ran in a chat: %q", h.a.notice)
	}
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

func TestCommentsGoToASessionAsOneMessage(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "changed", 25: "later"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+changed")
	h.press("ga")
	if h.a.mode != modeCommand || string(h.a.cmd.text) != "comment " {
		t.Fatalf("mode %v, command line %q", h.a.mode, string(h.a.cmd.text))
	}
	h.press("why this name?", "<CR>")
	if strings.Count(h.screen(), "1 comment to send · :comments send") != 2 {
		t.Fatalf("the header and the command line should say what is next:\n%s", h.screen())
	}
	h.see("✎ why this name?")
	h.cursorTo("+later")
	h.press("V", "ga", "<CR>")
	h.see("2 comments to send")
	if got := h.a.rows(h.a.cur)[h.a.cur.Cur+1].Text(); got != "✎ no text" {
		t.Fatalf("under the line is %q", got)
	}
	h.press(":comments send", "<CR>")
	if h.a.mode != modePicker || h.a.picker.title != "send 2 comments to" || h.a.picker.items[0].label != "main" ||
		!strings.HasPrefix(h.a.picker.items[0].detail, "opened this diff") {
		t.Fatalf("picker = %+v", h.a.picker)
	}
	h.press("<CR>")
	if len(h.srv.sent) != 1 {
		t.Fatalf("sent %q", h.srv.sent)
	}
	msg := h.srv.sent[0]
	for _, want := range []string{"main: Review comments on the work tree:", "1. a.go:1\nwhy this name?\n```diff\n", "+changed", "2. a.go:25\n```diff\n+later\n```"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("no %q in:\n%s", want, msg)
		}
	}
	if strings.Contains(h.screen(), "to send") {
		t.Fatal("sent comments still count")
	}
	h.press(":comments send api-tests", "<CR>")
	if len(h.srv.sent) != 1 {
		t.Fatal("sent comments went out twice")
	}
}

// TestASentCommentShowsHowFarItIs: the turn that counts is the one that
// begins with the comments, not one that ran when they were sent.
func TestASentCommentShowsHowFarItIs(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "changed"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+changed")
	h.press("V", "ga", "refuse 0", "<CR>", ":comments send api-tests", "<CR>")
	h.see("✎ refuse 0 · sent to api-tests")
	event := func(kind protocol.EventKind, text string) {
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "api-tests",
			Event: &protocol.Event{Kind: kind, From: protocol.User, Text: text}})
		h.a.draw()
	}
	msg := strings.TrimPrefix(h.srv.sent[0], "api-tests: ")
	event(protocol.EventTurnEnd, "")
	h.see("· sent to api-tests")
	event(protocol.EventMessage, msg)
	event(protocol.EventTurnEnd, "")
	h.see("✎ refuse 0 · api-tests is done")
	h.see("api-tests is done with 1 comment · :diff! shows the change")

	// Its line changes: it leaves the diff, and :comments has it.
	edit(t, dir, map[int]string{3: "fixed"})
	h.press(":diff!", "<CR>")
	if strings.Contains(h.screen(), "refuse 0") {
		t.Fatalf("a comment shows under lines that are gone:\n%s", h.screen())
	}
	h.press(":comments", "<CR>")
	h.see("✎ refuse 0 · api-tests is done")
	h.see("a.go:3 · the work tree")
	h.see("+changed")
	h.press("<C-o>")

	// The next one that goes out takes the done one with it.
	h.cursorTo("+fixed")
	h.press("V", "ga", "again", "<CR>", ":comments send api-tests", "<CR>")
	if cs := h.a.cur.Buf.git.comments; len(cs) != 1 || cs[0].text != "again" {
		t.Fatalf("comments = %+v", cs)
	}
	event(protocol.EventMessage, strings.TrimPrefix(h.srv.sent[1], "api-tests: "))
	event(protocol.EventError, "no login")
	h.see("✎ again · api-tests failed")
}

func TestACommentIsDroppedAndTheCodeStays(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "changed", 25: "later"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+changed")
	h.press("V", "ga", "one", "<CR>")
	h.cursorTo("+later")
	h.press("V", "ga", "two", "<CR>")
	h.cursorTo("✎ one")
	h.press("X")
	if got := readText(t, filepath.Join(dir, "a.go")); !strings.Contains(got, "changed") {
		t.Fatal("X on a comment discarded the code")
	}
	if cs := h.a.cur.Buf.git.comments; len(cs) != 1 || cs[0].text != "two" {
		t.Fatalf("comments = %+v", cs)
	}
	if got := h.a.line(h.a.cur).Text(); got != "+changed" {
		t.Fatalf("the cursor is on %q", got)
	}
	// A closed file counts its comments.
	h.cursorTo("M a.go")
	h.press("=")
	h.see("✎ 1")
	h.press(":comments!", "<CR>")
	if len(h.a.cur.Buf.git.comments) != 0 {
		t.Fatal(":comments! keeps some")
	}
}

func TestAChatShowsAReviewAsOneRowAndKeepsIndentation(t *testing.T) {
	h := start(t)
	h.openDemo()
	msg := strings.TrimSpace(commentsText([]*diffComment{
		{where: "the work tree", path: "todo.py", line: 33, text: "refuse 0", body: []string{"         items.pop(n)"}},
		{where: "the work tree", path: "todo.py", line: 24, body: []string{"+\tprint(n)"}}}))
	b := h.a.chat("main")
	b.AddEvent(protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: msg})
	h.a.draw()
	h.see("▸ 2 comments · todo.py:33, todo.py:24")
	if strings.Contains(h.screen(), "items.pop") {
		t.Fatal("the code shows in a folded review")
	}
	h.press("<Esc>", "?2 comments", "<CR>", "za")
	h.see("▾ 2 comments")
	h.see("▎          items.pop(n)")
	h.see("▎ +    print(n)")
	b.SetPending([]protocol.Event{{From: protocol.User, Text: strings.Replace(msg, "todo.py:33", "a.py:1", 1)}})
	h.a.draw()
	h.see("2 comments · a.py:1, todo.py:24")
	b.SetPending(nil)
	b.AddEvent(protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "Review comments on this?\n    indented"})
	h.a.draw()
	h.see("Review comments on this?")
	h.see("▎     indented")
}

func TestDiffRefreshShowsAnAgentsEditWithoutMovingTheCursor(t *testing.T) {
	dir := repo(t)
	// z.go's diff is longer than the window, so it can scroll.
	write(t, dir, "z.go", "z\n")
	gitOut(t, dir, "add", "z.go")
	gitOut(t, dir, "commit", "-q", "-m", "z")
	write(t, dir, "z.go", "zz\n"+strings.Repeat("more\n", 60))
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+zz")
	// Past scrolloff, so the window can keep the line where it is.
	h.press("1", "2", "j")
	want := h.a.line(h.a.cur).Text()
	row := h.a.cur.Cur - h.a.cur.Top
	// An agent edits a.go, which sorts above z.go.
	edit(t, dir, map[int]string{3: "agent edit"})
	h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main",
		Event: &protocol.Event{Kind: protocol.EventToolDone, ID: "t1", Added: 1, Removed: 1}})
	has := func() bool {
		for _, l := range h.a.rows(h.a.cur) {
			if strings.HasPrefix(l.Text(), "M a.go") {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("the diff should hold still until you refresh it")
	}
	h.press(":diff!", "<CR>")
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

func TestDiscardSomeLinesOfAHunk(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{4: "first new", 5: "second new"})
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+second new")
	h.press("V", "X")
	b, _ := os.ReadFile(filepath.Join(dir, "a.go"))
	if strings.Contains(string(b), "second new") || !strings.Contains(string(b), "first new") {
		t.Fatalf("notice %q, a.go:\n%s", h.a.notice, b)
	}
}

func TestDiscardABinaryFileKeepsIt(t *testing.T) {
	dir := repo(t)
	write(t, dir, "b.bin", "\x00\x01old")
	gitOut(t, dir, "add", "b.bin")
	gitOut(t, dir, "commit", "-q", "-m", "bin")
	write(t, dir, "b.bin", "\x00\x01new data")
	h := startIn(t, dir)
	h.cursorTo("M b.bin")
	h.press("X")
	p := strings.TrimSuffix(strings.TrimPrefix(h.a.notice, "discarded · git apply "), " brings it back")
	if _, err := git(dir, "", "apply", p); err != nil {
		t.Fatalf("notice %q: the copy does not bring it back: %v", h.a.notice, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.bin")); string(b) != "\x00\x01new data" {
		t.Fatalf("b.bin is %q", b)
	}
}

func TestAPathWithASpace(t *testing.T) {
	dir := repo(t)
	write(t, dir, "sp ace.txt", "a\n")
	gitOut(t, dir, "add", ".")
	gitOut(t, dir, "commit", "-q", "-m", "sp")
	write(t, dir, "sp ace.txt", "b\n")
	h := startIn(t, dir)
	h.cursorTo("M sp ace.txt")
	h.press("s")
	if out := gitOut(t, dir, "diff", "--cached", "--name-only"); out != "sp ace.txt\n" {
		t.Fatalf("notice %q, staged %q", h.a.notice, out)
	}
}

func TestUnstageSomeLinesOfANewFile(t *testing.T) {
	dir := repo(t)
	write(t, dir, "n.txt", "p\nq\nr\n")
	gitOut(t, dir, "add", "n.txt")
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+q")
	h.press("V", "u")
	if out := gitOut(t, dir, "show", ":n.txt"); out != "p\nr\n" {
		t.Fatalf("notice %q, index %q", h.a.notice, out)
	}
}

func TestALiveRefreshKeepsTheSelection(t *testing.T) {
	dir := repo(t)
	write(t, dir, "z.go", "z\n")
	gitOut(t, dir, "add", "z.go")
	gitOut(t, dir, "commit", "-q", "-m", "z")
	write(t, dir, "z.go", "zz\nyy\n")
	h := startIn(t, dir)
	h.openDiffs()
	h.cursorTo("+yy")
	h.press("V")
	edit(t, dir, map[int]string{3: "agent edit"})
	st, err := readStatus(dir)
	b := h.a.bufs[gitDiffName]
	b.git.gen++
	h.a.handle(evGitStatus{gen: b.git.gen, st: st, err: err})
	h.a.draw()
	h.press("s")
	staged := gitOut(t, dir, "diff", "--cached")
	if strings.Contains(staged, "+zz") || !strings.Contains(staged, "+yy") || strings.Contains(staged, "agent edit") {
		t.Fatalf("staged:\n%s", staged)
	}
}
