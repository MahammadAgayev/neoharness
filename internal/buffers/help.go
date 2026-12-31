package buffers

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Help is :help: keys and what they do, in two columns.
type Help struct{ Rows []HelpLine }

// HelpLine is a key and what it does, a heading when there is no key, or a
// line of its own.
type HelpLine struct {
	Key, What string
	L         styled.Line
}

// keyCol is where the text of a row starts.
const keyCol = 31

func (h *Help) Lines(w int, th *styled.Theme, _ int) []styled.Line {
	pad := []styled.Span{{Text: "  ", Style: th.Fg}}
	var out []styled.Line
	for i, r := range h.Rows {
		from := len(out)
		switch {
		case r.What == "":
			out = append(out, r.L)
		case r.Key == "":
			out = append(out, styled.Wrap([]styled.Span{{Text: r.What, Style: th.Fg3}}, w, pad, pad)...)
		// The keys take a column when the window has room for it; else the
		// text goes on the next line.
		case w >= keyCol+30:
			out = append(out, styled.Wrap([]styled.Span{{Text: r.What, Style: th.Fg2}}, w, []styled.Span{{Text: "  ", Style: th.Fg}, {Text: r.Key + strings.Repeat(" ", max(keyCol-2-styled.Width(r.Key), 1)), Style: th.Accent}},
				[]styled.Span{{Text: strings.Repeat(" ", keyCol), Style: th.Fg}})...)
		default:
			in := []styled.Span{{Text: "      ", Style: th.Fg}}
			out = append(out, styled.Wrap([]styled.Span{{Text: r.Key, Style: th.Accent}}, w, pad, pad)...)
			out = append(out, styled.Wrap([]styled.Span{{Text: r.What, Style: th.Fg2}}, w, in, in)...)
		}
		for j := range out[from:] {
			out[from+j].Block = i
		}
	}
	return out
}

func (h *Help) Live() bool      { return false }
func (h *Help) Toggle(int) bool { return false }
