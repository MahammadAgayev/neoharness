package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProjectIsTheGitRootElseTheFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	if got, err := projectDir(); err != nil || got != sub {
		t.Errorf("without git = %q, %v, want %q", got, err, sub)
	}
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Skip("no git")
	}
	if got, err := projectDir(); err != nil || got != root {
		t.Errorf("in a checkout = %q, %v, want %q", got, err, root)
	}
}
