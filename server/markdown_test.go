package server

import (
	"slices"
	"testing"
)

// TestAHeadingInCodeIsCode: a "#" line in a code block is a comment of the
// code, not the document's title or a section.
func TestAHeadingInCodeIsCode(t *testing.T) {
	doc := "```sh\n# install the tools\n```\n\n# Setup\n"
	if got := title(doc, "fallback"); got != "Setup" {
		t.Errorf("title = %q, want Setup", got)
	}
	if got := title("#hashtag\n# Real", "fallback"); got != "Real" {
		t.Errorf("title = %q, want Real", got)
	}
	old := "# Steps\n~~~\n# not a section\na\nb\nrun\n~~~\n"
	new := "# Steps\n~~~\n# not a section\na\nb\nrun twice\n~~~\n"
	if _, sections, _, _ := unifiedDiff(old, new); !slices.Equal(sections, []string{"# Steps"}) {
		t.Errorf("sections = %q, want the heading above the code", sections)
	}
}
