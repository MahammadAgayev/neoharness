package tui

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Help is :help: keys and what they do, in two columns.
type Help struct{ rows []helpLine }

// helpLine is a key and what it does, a heading when there is no key, or a
// line of its own.
type helpLine struct {
	key, what string
	l         styled.Line
}

// keyCol is where the text of a row starts.
const keyCol = 31

func (h *Help) Lines(w int, th *styled.Theme, _ int) []styled.Line {
	pad := []styled.Span{{Text: "  ", Style: th.Fg}}
	var out []styled.Line
	for _, r := range h.rows {
		switch {
		case r.what == "":
			out = append(out, r.l)
		case r.key == "":
			out = append(out, styled.Wrap([]styled.Span{{Text: r.what, Style: th.Fg3}}, w, pad, pad)...)
		// The keys take a column when the window has room for it; else the
		// text goes on the next line.
		case w >= keyCol+30:
			out = append(out, styled.Wrap([]styled.Span{{Text: r.what, Style: th.Fg2}}, w, []styled.Span{{Text: "  ", Style: th.Fg}, {Text: r.key + strings.Repeat(" ", max(keyCol-2-styled.Width(r.key), 1)), Style: th.Accent}},
				[]styled.Span{{Text: strings.Repeat(" ", keyCol), Style: th.Fg}})...)
		default:
			in := []styled.Span{{Text: "      ", Style: th.Fg}}
			out = append(out, styled.Wrap([]styled.Span{{Text: r.key, Style: th.Accent}}, w, pad, pad)...)
			out = append(out, styled.Wrap([]styled.Span{{Text: r.what, Style: th.Fg2}}, w, in, in)...)
		}
	}
	return out
}

func (h *Help) Live() bool      { return false }
func (h *Help) Toggle(int) bool { return false }
