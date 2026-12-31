package styled

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// Renderer turns the lines of a document into marks, for a view of width
// cells. A line that did not change is the same pointer as in the call before.
type Renderer interface {
	Marks(lines []string, width int) ([]*MarkedLine, error)
	Close()
}

// MarkedLine is the marks of one line.
type MarkedLine struct{ Marks []Mark }

// Mark is one mark on a line; the Neovim renderer lists the fields.
type Mark struct {
	Col, Stop        int
	Hide             bool
	Group, URL       string
	Head             int
	Code             *string
	Text, Lead, Rest []MarkSpan
	Rows             [][]MarkSpan
	Below            []MarkSpan
}

// MarkSpan is text a mark draws; Group names its style (viewStyle).
type MarkSpan struct {
	Text, Group, URL string
	Bold             bool
}

// DocView draws a file with a plugin's renderer. Each source line keeps its
// own rows so the cursor can still point to the source.
type DocView struct {
	rows map[*MarkedLine][]Line
	w    int
	th   *Theme
	// Err is why the renderer failed on this text.
	Err error
}

// Draw returns the rows of each source line, at most w cells wide, or nil
// when the source itself should show.
func (v *DocView) Draw(src [][]rune, w int, th *Theme) [][]Line {
	v.Err = nil
	if th.Markdown == nil {
		return nil
	}
	margin := []Span{{"  ", th.Fg}}
	lines := make([]string, len(src))
	for i, l := range src {
		lines[i] = string(l)
	}
	marks, err := th.Markdown.Marks(lines, w-2)
	if err != nil {
		v.Err = err
		return nil
	}
	if v.w != w || v.th != th {
		v.rows, v.w, v.th = nil, w, th
	}
	rows, kept := make([][]Line, len(lines)), make(map[*MarkedLine][]Line, len(lines))
	for i := 0; i < len(lines); i++ {
		if lang := codeOf(marks[i]); lang != nil {
			end := i + 1
			for end < len(lines) && codeOf(marks[end]) != nil {
				end++
			}
			for k, spans := range highlight(lines[i:end], *lang, th) {
				rows[i+k] = []Line{{Prefix: append(CloneSpans(margin), viewSpans(marks[i].Marks[0].Lead, th)...), Spans: spans}}
			}
			i = end - 1
			continue
		}
		m := marks[i]
		if kept[m] == nil {
			if kept[m] = v.rows[m]; kept[m] == nil {
				kept[m] = markedRows(lines[i], m.Marks, w, th, margin)
			}
		}
		rows[i] = slices.Clone(kept[m])
	}
	v.rows = kept
	return rows
}

func codeOf(l *MarkedLine) *string {
	if len(l.Marks) == 0 {
		return nil
	}
	return l.Marks[0].Code
}

// markedRows draws one source line with its marks.
func markedRows(line string, marks []Mark, w int, th *Theme, margin []Span) []Line {
	var out []Line
	first, rest, head := margin, margin, 0
	cuts := []int{0, len(line)}
	for _, m := range marks {
		if m.Rows != nil {
			for _, r := range m.Rows {
				out = append(out, Line{Prefix: margin, Spans: viewSpans(r, th)})
			}
			return out
		}
		if m.Lead != nil {
			first, rest = append(CloneSpans(margin), viewSpans(m.Lead, th)...), append(CloneSpans(margin), viewSpans(m.Rest, th)...)
		}
		head = max(head, m.Head)
		cuts = append(cuts, m.Col, m.Stop)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	var spans []Span
	for i, at := range cuts {
		for _, m := range marks {
			if m.Text != nil && m.Col == at {
				spans = append(spans, viewSpans(m.Text, th)...)
			}
		}
		if at == len(line) {
			break
		}
		st, hidden := th.Fg, false
		for _, m := range marks {
			if m.Col <= at && at < m.Stop {
				hidden = hidden || m.Hide || m.Lead != nil
				st = viewStyle(th, st, m.Group, m.URL)
			}
		}
		if !hidden {
			spans = append(spans, Span{strings.ReplaceAll(line[at:cuts[i+1]], "\t", "    "), st})
		}
	}
	out = Wrap(spans, w, first, rest)
	if head > 0 {
		out[0].Msg, out[0].Head = true, head
	}
	for _, m := range marks {
		if m.Below != nil {
			// Off -1: the row is not text of the line.
			out = append(out, Line{Prefix: margin, Off: -1, Spans: viewSpans(m.Below, th)})
		}
	}
	return out
}

func viewSpans(from []MarkSpan, th *Theme) []Span {
	var out []Span
	for _, s := range from {
		st := viewStyle(th, th.Fg, s.Group, s.URL)
		if s.Bold {
			st = st.Bold(true)
		}
		out = append(out, Span{s.Text, st})
	}
	return out
}

// viewStyle is a renderer's group on top of st.
func viewStyle(th *Theme, st tcell.Style, group, url string) tcell.Style {
	switch group {
	case "Bold":
		return st.Bold(true)
	case "Italic":
		return st.Italic(true)
	case "Strike":
		return st.StrikeThrough(true)
	case "Checked":
		return th.Fg3.StrikeThrough(true)
	case "Heading":
		return th.Fg2.Bold(true)
	case "Label":
		return th.Fg3.Italic(true)
	case "Link":
		return LinkStyle(th, url)
	case "Code":
		return th.Code
	case "Fg2":
		return th.Fg2
	case "Fg3":
		return th.Fg3
	case "Accent":
		return th.Accent
	case "Run":
		return th.Run
	case "Done":
		return th.Done
	case "Wait":
		return th.Wait
	case "Alert":
		return th.Alert
	}
	return st
}
