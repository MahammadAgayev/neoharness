package prompts

import (
	"strings"
	"testing"
)

func TestTheSessionPromptFillsEveryPlaceholder(t *testing.T) {
	got := Session(SessionInput{Workspace: "demo", Name: "api-tests", Location: "/src/proj"})
	if strings.Contains(got, "{{") {
		t.Error("the prompt has an unfilled placeholder")
	}
	for _, want := range []string{`"demo"`, `"api-tests"`, "/src/proj"} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt is missing %s", want)
		}
	}
}

func TestCompactPrompt(t *testing.T) {
	if got := Compact(""); strings.Contains(got, "{{") || strings.Contains(got, "Focus on") {
		t.Errorf("no focus: %q", got)
	}
	if got := Compact(" the auth bug "); !strings.Contains(got, "Focus on: the auth bug\n") {
		t.Errorf("focus: %q", got)
	}
}
