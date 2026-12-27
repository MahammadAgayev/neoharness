package tui

import "testing"

func TestPatchOfSomeLines(t *testing.T) {
	f := parseDiff("diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n-c\n+B\n+C\n")[0]
	if f.Path != "x" || f.Added != 2 || f.Removed != 2 || len(f.Hunks) != 1 {
		t.Fatalf("%+v", f)
	}
	// Keep the first removal and the first addition.
	got := f.patch(0, func(i int) bool { return i == 1 || i == 3 }, false)
	want := "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n c\n+B\n"
	if got != want {
		t.Fatalf("forward:\n%s", got)
	}
	got = f.patch(0, func(i int) bool { return i == 1 || i == 3 }, true)
	want = "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n C\n"
	if got != want {
		t.Fatalf("reverse:\n%s", got)
	}
	if f.patch(0, func(int) bool { return false }, false) != "" {
		t.Fatal("a patch with no change")
	}
}
