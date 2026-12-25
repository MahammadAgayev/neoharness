package tui

import (
	"strings"
	"testing"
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
