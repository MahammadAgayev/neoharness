package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func startReview(t *testing.T, dir string) *neoharness {
	h := start(t)
	h.openDemo()
	h.a.dir = dir
	h.press(":diff", "<CR>")
	return h
}

func (h *neoharness) hides(text string) {
	h.t.Helper()
	if strings.Contains(h.screen(), text) {
		h.t.Fatalf("%q shows:\n%s", text, h.screen())
	}
}

func TestDiffShowsOneChunkAtATime(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "top change", 25: "bottom change"})
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "sub/new.txt", "brand new\n")
	h := startReview(t, dir)
	h.see("a.go  1 of 3  not committed")
	h.see("3 +top change")
	h.hides("bottom change")
	if l := h.a.ed.Line(h.a.ed.Cur); !strings.HasPrefix(l.Text(), "-") {
		t.Fatalf("the cursor is on %q, not on the change", l.Text())
	}
	h.press("[c")
	h.see("the first chunk")
	h.press("]c")
	h.see("2 of 3")
	h.see("+bottom change")
	h.hides("top change")
	h.press("]c")
	h.see("sub/new.txt  3 of 3  new file")
	h.see("+brand new")
	h.press("]c")
	h.see("the last chunk")
	h.press("2", "[c")
	h.see("+top change")
}

// TestDiffShowsWhatNoRemoteHas: an agent's commits are part of the work to
// review, until they are pushed.
func TestDiffShowsWhatNoRemoteHas(t *testing.T) {
	dir := repo(t)
	gitOut(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	h := startReview(t, dir)
	h.see("nothing to review  not pushed")
	h.press("]c", "ga")
	h.see("no chunk here")
	edit(t, dir, map[int]string{3: "committed"})
	gitOut(t, dir, "commit", "-qam", "two")
	edit(t, dir, map[int]string{25: "not committed yet"})
	h.press(":diff!", "<CR>")
	h.see("1 of 2  not pushed")
	h.see("+committed")
	h.press("]c")
	h.see("+not committed yet")
	gitOut(t, dir, "update-ref", "refs/remotes/origin/feat", "HEAD")
	h.press(":diff!", "<CR>")
	h.see("1 of 1")
	h.see("+not committed yet")
	// With a base, it is the work since the branch left it, and ! keeps it.
	h.press(":diff origin/main", "<CR>")
	h.see("of 2  since origin/main")
	h.press(":diff!", "<CR>")
	h.see("of 2  since origin/main")
	h.press(":diff nope", "<CR>")
	h.see("no commit or branch nope")
	h.see("since origin/main")
}

func TestDiffBeforeTheFirstCommit(t *testing.T) {
	dir := repo(t)
	gitOut(t, dir, "update-ref", "-d", "HEAD")
	h := startReview(t, dir)
	h.see("a.go  1 of 1  new file  not committed")
	// Commits before the first push show too.
	gitOut(t, dir, "commit", "-qm", "one")
	gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "two")
	other := strings.TrimSpace(gitOut(t, dir, "commit-tree", buffers.EmptyTree, "-m", "other"))
	gitOut(t, dir, "update-ref", "refs/remotes/origin/other", other)
	h.press(":diff", "<CR>")
	h.see("a.go  1 of 1  new file  not pushed")
}

func TestDiffComesBackToItsChunk(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "top", 14: "middle", 25: "bottom"})
	h := startReview(t, dir)
	h.press("]c", "j")
	h.see("+middle")
	row := h.a.ed.Cur.Cur
	h.press("<C-o>")
	// A file that sorts first moves the count, not the chunk you read.
	write(t, dir, "0.txt", "x\n")
	gitOut(t, dir, "add", "0.txt")
	h.press("<Space>", "g")
	h.see("3 of 4")
	h.see("+middle")
	if h.a.ed.Cur.Cur != row {
		t.Fatalf("the cursor is on row %d, was on %d", h.a.ed.Cur.Cur, row)
	}
	// The agent changes it: the diff shows the new text of the same place.
	edit(t, dir, map[int]string{14: "fixed"})
	h.press(":diff!", "<CR>")
	h.see("3 of 4")
	h.see("+fixed")
	// It is gone: the diff shows what is nearest in the file.
	gitOut(t, dir, "commit", "-qam", "all")
	edit(t, dir, map[int]string{25: "last"})
	h.press(":diff!", "<CR>")
	h.see("1 of 1")
	h.see("+last")
}

func TestGaPutsTheChunkInThePrompt(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "one", 4: "two", 25: "later"})
	h := startReview(t, dir)
	h.press("ga")
	if h.a.ed.Mode != editor.ModeInsert || h.a.ed.Cur.Buf.Session != "main" {
		t.Fatalf("mode %v in %q", h.a.ed.Mode, h.a.ed.Cur.Buf.Name)
	}
	h.press("better names", "<Esc>", "<C-o>")
	h.see("1 of 2")
	h.press("]c")
	h.cursorTo("+later")
	h.press("V", "ga", "why?")
	if got := h.a.chat("main").Prompt().Text(); got != "a.go:3-4 better names\na.go:25 why?" {
		t.Fatalf("prompt %q", got)
	}
	h.press("<CR>")
	if len(h.srv.sent) != 1 || !strings.Contains(h.srv.sent[0], "a.go:3-4 better names\na.go:25 why?") {
		t.Fatalf("sent %q", h.srv.sent)
	}
}

func TestGaGoesToAnOpenSession(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "one"})
	h := startReview(t, dir)
	v := h.a.srv.sessions["main"]
	v.State = protocol.StateResolved
	h.a.srv.sessions["main"] = v
	h.press("ga")
	if s := h.a.ed.Cur.Buf.Session; s == "main" || h.a.srv.sessions[s].State == protocol.StateResolved || h.a.ed.Mode != editor.ModeInsert {
		t.Fatalf("ga went to %q, mode %v", s, h.a.ed.Mode)
	}
}

func TestALongLineOfAChunkWraps(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: strings.Repeat("word ", 80) + "THE END"})
	h := startReview(t, dir)
	h.see("THE END")
	h.press("G")
	if n := len(h.a.ed.Rows(h.a.ed.Cur).All()); h.a.ed.Cur.Cur != n-1 {
		t.Fatalf("G is on row %d of %d", h.a.ed.Cur.Cur, n)
	}
}

func TestDiffInAFolderOfTheRepository(t *testing.T) {
	dir := repo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	edit(t, dir, map[int]string{3: "outside"})
	write(t, dir, "sub/in.txt", "x\n")
	h := startReview(t, sub)
	h.see("../a.go  1 of 2")
	var ran string
	h.a.runTTY = func(_ string, command ...string) error { ran = strings.Join(command, " "); return nil }
	t.Setenv("VISUAL", "sh")
	h.cursorTo("+outside")
	h.press("<CR>")
	if ran != "sh +3 ../a.go" {
		t.Fatalf("<CR> ran %q", ran)
	}
	h.press("]c")
	h.see(" in.txt  2 of 2")
	h.see("+x")
}

func TestDiffOfABinaryAndADeletedFile(t *testing.T) {
	dir := repo(t)
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "b.bin", "\x00\x01")
	h := startReview(t, dir)
	h.see("a.go  1 of 2  deleted")
	h.press("]c")
	h.see("binary")
	h.press("ga")
	if got := h.a.ed.Cur.Buf.Prompt().Text(); got != "b.bin " {
		t.Fatalf("prompt %q", got)
	}
}

func TestStageOpensFromTheDiff(t *testing.T) {
	dir := repo(t)
	edit(t, dir, map[int]string{3: "one"})
	h := startReview(t, dir)
	h.press("=")
	h.see("Unstaged (1)")
	// The first key works at once: the cursor starts on a file.
	h.press("=")
	h.see("+one")
	h.press("<C-o>")
	h.see("1 of 1")
}
