package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// stackRepo is main, then feat/base with line 2 changed, then feat/top on
// it with line 20 changed; feat/top is checked out.
func stackRepo(t *testing.T) string {
	t.Helper()
	dir := repo(t)
	gitOut(t, dir, "checkout", "-q", "-b", "feat/base")
	edit(t, dir, map[int]string{2: "base change"})
	gitOut(t, dir, "commit", "-q", "-am", "base")
	gitOut(t, dir, "checkout", "-q", "-b", "feat/top")
	edit(t, dir, map[int]string{20: "top change"})
	gitOut(t, dir, "commit", "-q", "-am", "top")
	return dir
}

func noGh(string, ...string) (string, error) { return "", errNoGh }

func startStack(t *testing.T, dir string, gh ghFunc) *neoharness {
	h := start(t)
	h.openDemo()
	h.a.dir, h.a.gh = dir, gh
	return h
}

func TestDiffACommitIsReadOnly(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, noGh)
	h.press(":diff HEAD", "<CR>")
	h.openDiffs()
	h.see(" top")
	h.see("1 file  +1  −1")
	h.see("+top change")
	if strings.Contains(h.screen(), "base change") {
		t.Fatalf("one commit shows another:\n%s", h.screen())
	}
	h.cursorTo("+top change")
	h.press("s")
	if !strings.Contains(h.a.notice, "read-only") {
		t.Fatalf("notice %q", h.a.notice)
	}
	if out := gitOut(t, dir, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("staged %q", out)
	}
}

func TestDiffARange(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, noGh)
	h.press(":diff main..feat/top", "<CR>")
	h.openDiffs()
	h.see("main ← feat/top")
	h.see("+base change")
	h.see("+top change")
}

func TestDiffABranchOfTheStack(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, noGh)
	h.press(":diff @", "<CR>")
	h.openDiffs()
	h.see("feat/base ← feat/top")
	h.see("base guessed")
	h.see("+top change")
	if strings.Contains(h.screen(), "base change") {
		t.Fatalf("@ shows its parent's change:\n%s", h.screen())
	}
	// [p goes down the stack, ]p up.
	h.press("[p")
	h.see("main ← feat/base")
	h.openDiffs()
	h.see("+base change")
	h.press("]p")
	h.see("feat/base ← feat/top")
	h.press("]p")
	if !strings.Contains(h.a.notice, "end of the stack") {
		t.Fatalf("notice %q", h.a.notice)
	}
	// A base set in git config is not a guess.
	gitOut(t, dir, "config", "branch.feat/top.neoharness-base", "main")
	h.press(":diff feat/top", "<CR>")
	h.see("main ← feat/top")
	if strings.Contains(h.screen(), "guessed") {
		t.Fatal("a set base shows as guessed")
	}
}

func TestOpenAFileOfABranchNotCheckedOut(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, noGh)
	h.press(":diff feat/base", "<CR>")
	h.openDiffs()
	h.cursorTo("+base change")
	h.press("<CR>")
	if h.a.cur.Buf.Kind != KindTool || h.a.cur.Buf.Title != "a.go @ "+short(gitOut(t, dir, "rev-parse", "feat/base")) {
		t.Fatalf("in %v %q", h.a.cur.Buf.Kind, h.a.cur.Buf.Title)
	}
	if got := h.a.line(h.a.cur).Text(); got != "base change" {
		t.Fatalf("cursor on %q", got)
	}
}

// fakeGh answers pr view and pr list from prs.
func fakeGh(prs ...ghPR) ghFunc {
	return func(_ string, args ...string) (string, error) {
		switch args[1] {
		case "view":
			for _, p := range prs {
				if fmt.Sprint(p.Number) == args[2] {
					b, _ := json.Marshal(p)
					return string(b), nil
				}
			}
			return "", fmt.Errorf("gh: no pull request %s", args[2])
		case "list":
			b, _ := json.Marshal(prs)
			return string(b), nil
		}
		return "", fmt.Errorf("gh %v", args)
	}
}

func stackPRs(t *testing.T, dir string) []ghPR {
	rev := func(r string) string { return strings.TrimSpace(gitOut(t, dir, "rev-parse", r)) }
	top := ghPR{Number: 8, Title: "add retry", URL: "https://example.com/pr/8", HeadRefName: "feat/top", BaseRefName: "feat/base",
		HeadRefOid: rev("feat/top"), BaseRefOid: rev("feat/base"), ReviewDecision: "CHANGES_REQUESTED"}
	top.Checks = append(top.Checks, struct {
		Name       string `json:"name"`
		Context    string `json:"context"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		State      string `json:"state"`
	}{Name: "lint", Status: "COMPLETED", Conclusion: "FAILURE"})
	base := ghPR{Number: 7, Title: "split client", URL: "https://example.com/pr/7", HeadRefName: "feat/base", BaseRefName: "main",
		HeadRefOid: rev("feat/base"), BaseRefOid: rev("main"), ReviewDecision: "APPROVED"}
	return []ghPR{top, base}
}

// settleGit waits for what the diff reads in the background.
func (h *neoharness) settleGit() {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		if b := h.a.bufs[gitDiffName]; b != nil && !b.git.loading && !h.a.stackBusy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.a.draw()
}

func TestDiffAPullRequest(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, nil)
	h.a.gh = fakeGh(stackPRs(t, dir)...)
	h.press(":diff #8", "<CR>")
	h.settleGit()
	h.openDiffs()
	h.see("#8 add retry")
	h.see("feat/base ← feat/top")
	h.see("ci fail (lint)")
	h.see("changes requested")
	h.see("+top change")
	if fg := h.fgAt("ci fail (lint)"); fg != fgOf(h.a.th.Alert) {
		t.Fatalf("a failed check is %v", fg)
	}
	var opened string
	h.a.openURL = func(c ...string) error { opened = c[len(c)-1]; return nil }
	h.press("gg", "gx")
	if opened != "https://example.com/pr/8" {
		t.Fatalf("gx opened %q", opened)
	}
	h.cursorTo("+top change")
	prs := stackPRs(t, dir)
	prs[0].Title = "updated title"
	h.a.gh = fakeGh(prs...)
	h.press(":diff!", "<CR>")
	h.see("+top change")
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(h.screen(), "updated title") && time.Now().Before(deadline); {
		for h.s.HasPendingEvent() {
			h.a.handle(h.s.PollEvent())
		}
		h.a.draw()
		time.Sleep(5 * time.Millisecond)
	}
	h.see("updated title")
	if got := h.a.line(h.a.cur).Text(); !strings.Contains(got, "+top change") {
		t.Fatalf("refresh moved the cursor to %q", got)
	}
	// ]p and [p walk the pull requests.
	h.cursorTo("+top change")
	h.press("[p")
	h.settleGit()
	h.see("#7 split client")
	h.see("approved")
	h.press(":stack", "<CR>")
	h.see("#8 updated title")
	h.see("feat/top ← feat/base · ci fail (lint) · changes requested")
}

func TestAFailingGhStillHasTheLocalStack(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, func(string, ...string) (string, error) { return "", fmt.Errorf("gh: HTTP 502") })
	h.press(":diff feat/base", "<CR>")
	h.settleGit()
	h.press("]p")
	h.see("feat/base ← feat/top")
}

func TestThePullRequestNeedsGh(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, noGh)
	h.press(":diff #8", "<CR>")
	h.settleGit()
	h.see("gh not found: use :diff a..b")
}

func TestChainStack(t *testing.T) {
	es := chainStack([]stackEntry{
		{spec: "c", head: "c", base: "b"},
		{spec: "a", head: "a", base: "main"},
		{spec: "b", head: "b", base: "a"},
		{spec: "x", head: "x", base: "main"},
	})
	var got []string
	for _, e := range es {
		got = append(got, e.spec)
	}
	if strings.Join(got, " ") != "a b c x" {
		t.Fatalf("order %v", got)
	}
}

func TestTheTrunkWinsATieForParent(t *testing.T) {
	dir := stackRepo(t)
	gitOut(t, dir, "branch", "old", "main")
	if p, _ := stackParent(dir, "feat/base"); p != "main" {
		t.Fatalf("parent of feat/base is %q", p)
	}
}

func TestNoPullRequestsMeansTheLocalStack(t *testing.T) {
	dir := stackRepo(t)
	h := startStack(t, dir, func(string, ...string) (string, error) { return "[]", nil })
	h.press(":diff feat/base", "<CR>")
	h.settleGit()
	h.press("]p")
	h.see("feat/base ← feat/top")
}

func TestOpenADirtyFileOfTheCheckoutReadOnly(t *testing.T) {
	dir := stackRepo(t)
	edit(t, dir, map[int]string{1: "a new first line"})
	h := startStack(t, dir, noGh)
	h.press(":diff @", "<CR>")
	h.openDiffs()
	h.cursorTo("+top change")
	ran := ""
	h.a.runTTY = func(_ string, c ...string) error { ran = strings.Join(c, " "); return nil }
	h.press("<CR>")
	if ran != "" || h.a.cur.Buf.Kind != KindTool {
		t.Fatalf("ran %q, in %v", ran, h.a.cur.Buf.Kind)
	}
}

func TestAPullRequestOfAForkFetchesFromItsRepository(t *testing.T) {
	dir := repo(t)
	gitOut(t, dir, "remote", "add", "origin", "git@github.com:me/tool.git")
	gitOut(t, dir, "remote", "add", "upstream", "https://github.com/them/tool.git")
	if r := prRemote(dir, "https://github.com/them/tool/pull/3"); r != "upstream" {
		t.Fatalf("remote %q", r)
	}
	if r := prRemote(dir, "https://github.com/me/tool/pull/3"); r != "origin" {
		t.Fatalf("remote %q", r)
	}
}
