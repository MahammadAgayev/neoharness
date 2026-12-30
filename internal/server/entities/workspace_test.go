package entities

import (
	"strings"
	"testing"
)

func TestAWorkspacesIDIsThePathAsClaudeCodeWritesIt(t *testing.T) {
	for pin, want := range map[string]string{
		"/src/EcoSteaMobile":      "-src-EcoSteaMobile",
		"/src/my_api.v2":          "-src-my-api-v2",
		`C:\src\api`:              "C--src-api",
		strings.Repeat("/a", 200): strings.Repeat("-a", 100),
	} {
		if got := (Workspace{Pin: pin}).ID(); got != want {
			t.Errorf("the ID of %q = %q, want %q", pin, got, want)
		}
	}
}

func TestAWorkspacesLabelTellsItFromTheOthers(t *testing.T) {
	for _, c := range []struct{ pins, want string }{
		{"/work/api /src/todo", "api todo"},
		{"/work/api /private/api", "work/api private/api"},
		{"/a/x/api /b/x/api /c/api", "a/x/api b/x/api c/api"},
		{"/work/api /work/my-api", "api my-api"},
		// One path inside the other, and two workspaces of one folder.
		{"/api /work/api", "n0 work/api"},
		{"/work/api /work/api", "n0 n1"},
	} {
		var all []Workspace
		for i, pin := range strings.Fields(c.pins) {
			all = append(all, Workspace{Name: "n" + string(rune('0'+i)), Pin: pin})
		}
		var got []string
		for _, w := range all {
			got = append(got, w.Label(all))
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s show as %q, want %q", c.pins, got, c.want)
		}
	}
	if got := (Workspace{Name: "old"}).Label([]Workspace{{Name: "-src-old", Pin: "/src/old"}}); got != "old" {
		t.Errorf("one with no folder shows as %q", got)
	}
}
