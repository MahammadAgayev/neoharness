package tui

import "strings"

// Help is :help: keys and what they do, in two columns.
type Help struct{ rows []helpLine }

// helpLine is a key and what it does, a heading when there is no key, or a
// line of its own.
type helpLine struct {
	key, what string
	l         Line
}

// keyCol is where the text of a row starts.
const keyCol = 31

func (h *Help) Lines(w int, th *Theme, _ int) []Line {
	pad := []Span{{"  ", th.Fg}}
	var out []Line
	for _, r := range h.rows {
		switch {
		case r.what == "":
			out = append(out, r.l)
		case r.key == "":
			out = append(out, wrap([]Span{{r.what, th.Fg3}}, w, pad, pad)...)
		// The keys take a column when the window has room for it; else the
		// text goes on the next line.
		case w >= keyCol+30:
			out = append(out, wrap([]Span{{r.what, th.Fg2}}, w, []Span{{"  ", th.Fg}, {r.key + strings.Repeat(" ", max(keyCol-2-width(r.key), 1)), th.Accent}},
				[]Span{{strings.Repeat(" ", keyCol), th.Fg}})...)
		default:
			in := []Span{{"      ", th.Fg}}
			out = append(out, wrap([]Span{{r.key, th.Accent}}, w, pad, pad)...)
			out = append(out, wrap([]Span{{r.what, th.Fg2}}, w, in, in)...)
		}
	}
	return out
}

func (h *Help) Live() bool      { return false }
func (h *Help) Toggle(int) bool { return false }
