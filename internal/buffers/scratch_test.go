package buffers

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Each key asks for the lines several times, so a large chunk wraps once per
// width and not once per call.
func TestAWrappedScratchKeepsItsRows(t *testing.T) {
	text := func(s string) []styled.Line { return []styled.Line{{Spans: []styled.Span{{Text: s}}}} }
	s := &Scratch{wraps: true}
	s.SetLines(text(strings.Repeat("x", 100)))
	wide := s.Lines(80, nil, 0)
	if &s.Lines(80, nil, 0)[0] != &wide[0] {
		t.Error("the same width wrapped again")
	}
	if n := len(s.Lines(30, nil, 0)); n <= len(wide) {
		t.Errorf("%d rows at a narrow width, want more than %d", n, len(wide))
	}
	s.SetLines(text("new"))
	if got := s.Lines(30, nil, 0); len(got) != 1 || got[0].Text() != "new" {
		t.Errorf("old rows after new lines: %v", got)
	}
}
