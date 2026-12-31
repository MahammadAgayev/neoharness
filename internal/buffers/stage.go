package buffers

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/MahammadAgayev/neoharness/internal/shared/linediff"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// The sections of the diff buffer, in the order they show.
const (
	secUnstaged = iota
	SecStaged
	SecUntracked
)

var secNames = [...]string{"Unstaged", "Staged", "Untracked"}

// Stage is :stage: the project's work tree as git sees it,
// as fugitive's status: a line per file, and = shows its diff inline.
type Stage struct {
	Scratch
	St  GitStatus
	Err string
	// Rows say what each line of the buffer is, by its index.
	Rows []GitRow
	// Open are the files whose diff shows, by section and path.
	Open map[string]bool
}

// GitRow is what a line of the buffer shows. hunk is -1 on the file's own
// line, line is -1 on a hunk's header.
type GitRow struct{ Sec, File, Hunk, Line int }

func (g *Stage) Section(sec int) []gitFile {
	switch sec {
	case secUnstaged:
		return g.St.Unstaged
	case SecStaged:
		return g.St.Staged
	case SecUntracked:
		return g.St.Untracked
	}
	return nil
}

func (g *Stage) File(r GitRow) *gitFile {
	fs := g.Section(r.Sec)
	if r.File < 0 || r.File >= len(fs) {
		return nil
	}
	return &fs[r.File]
}

func (g *Stage) Find(sec int, path string) int {
	for i, f := range g.Section(sec) {
		if f.Path == path {
			return i
		}
	}
	return -1
}

// FileRow is the row of a file's own line.
func (g *Stage) FileRow(sec, file int) int {
	for i, r := range g.Rows {
		if r.Sec == sec && r.File == file {
			return i
		}
	}
	return 0
}

func FoldKey(sec int, path string) string { return strconv.Itoa(sec) + "\x00" + path }

// Draw lays the status out: the branch, then each section that has
// files, each file with its diff if open.
func (g *Stage) Draw(th *styled.Theme) {
	in := []styled.Span{{Text: " ", Style: th.Fg}}
	none := GitRow{Sec: -1, File: -1, Hunk: -1, Line: -1}
	var lines []styled.Line
	var rows []GitRow
	g.changes = nil
	add := func(l styled.Line, r GitRow) {
		l.Prefix = append(append([]styled.Span{}, in...), l.Prefix...)
		lines, rows = append(lines, l), append(rows, r)
	}
	if g.Err != "" {
		add(styled.Line{Spans: []styled.Span{{Text: g.Err, Style: th.Alert}}}, none)
		g.lines = lines
		g.Rows = rows
		return
	}
	head := g.St.Head
	if head == "" || head == "(detached)" {
		head = "detached"
	}
	add(styled.Line{Spans: []styled.Span{{Text: "head ", Style: th.Fg3}, {Text: head, Style: th.Fg}}}, none)
	empty := true
	for sec := range secNames {
		fs := g.Section(sec)
		if len(fs) == 0 {
			continue
		}
		empty = false
		add(styled.Line{}, none)
		add(styled.Line{Spans: []styled.Span{{Text: fmt.Sprintf("%s (%d)", secNames[sec], len(fs)), Style: th.Fg2}}}, GitRow{Sec: sec, File: -1, Hunk: -1, Line: -1})
		for fi, f := range fs {
			fr := GitRow{Sec: sec, File: fi, Hunk: -1, Line: -1}
			g.changes = append(g.changes, len(lines))
			spans := []styled.Span{{Text: string(f.Status) + " ", Style: th.Fg3}, {Text: f.Path, Style: th.Fg}}
			if f.Added > 0 {
				spans = append(spans, styled.Span{Text: fmt.Sprintf("  +%d", f.Added), Style: th.DiffAdd})
			}
			if f.Removed > 0 {
				spans = append(spans, styled.Span{Text: fmt.Sprintf("  −%d", f.Removed), Style: th.Fg3})
			}
			if f.Binary {
				spans = append(spans, styled.Span{Text: "  binary", Style: th.Fg3})
			}
			if f.IsConflict() {
				spans = append(spans, styled.Span{Text: "  conflict", Style: th.Wait})
			}
			add(styled.Line{Spans: spans, Item: f.Path, Src: firstLine(f)}, fr)
			if !g.Open[FoldKey(sec, f.Path)] {
				continue
			}
			gut := gutterWidth(f)
			for hi, h := range f.Hunks {
				if hi > 0 {
					g.changes = append(g.changes, len(lines))
				}
				add(styled.Line{Prefix: []styled.Span{{Text: strings.Repeat(" ", gut+1), Style: th.Fg}}, Spans: []styled.Span{{Text: h.Header, Style: th.Fg3}}, Item: f.Path, Src: max(h.NewStart, 1)},
					GitRow{Sec: sec, File: fi, Hunk: hi, Line: -1})
				for li, l := range hunkLines(th, f, h, gut) {
					add(l, GitRow{Sec: sec, File: fi, Hunk: hi, Line: li})
				}
			}
		}
	}
	if empty {
		add(styled.Line{}, none)
		add(styled.Line{Spans: []styled.Span{{Text: "nothing changed", Style: th.Fg3}}}, none)
	}
	g.lines = lines
	g.Rows = rows
}

// firstLine is where <CR> on a file's own line opens it: its first change.
func firstLine(f gitFile) int {
	if len(f.Hunks) > 0 {
		return max(f.Hunks[0].NewStart, 1)
	}
	return 1
}

// gutterWidth is the width of the widest line number in a file's diff.
func gutterWidth(f gitFile) int {
	n := 1
	for _, h := range f.Hunks {
		n = max(n, h.NewStart+len(h.Lines), h.OldStart+len(h.Lines))
	}
	return len(strconv.Itoa(n))
}

// hunkLines draws a hunk's lines: a gutter with the line's number in the
// new text (in the old one for a removed line), then the line. A removed
// line followed by the added line that replaced it marks only the words
// that differ.
func hunkLines(th *styled.Theme, f gitFile, h gitHunk, gut int) []styled.Line {
	out := make([]styled.Line, len(h.Lines))
	oldN, newN := h.OldStart, h.NewStart
	if f.IsConflict() {
		for i, l := range h.Lines {
			out[i] = styled.Line{Prefix: []styled.Span{{Text: strings.Repeat(" ", gut+1), Style: th.Fg}}, Spans: []styled.Span{{Text: untab(l), Style: th.Fg2}}, Item: f.Path}
		}
		return out
	}
	for i, l := range h.Lines {
		var num, src int
		st := th.Fg2
		switch l[0] {
		case '+':
			num, src, st = newN, newN, th.DiffAdd
			newN++
		case '-':
			num, src, st = oldN, newN, th.DiffDelete
			oldN++
		case ' ':
			num, src = newN, newN
			oldN++
			newN++
		default:
			st = th.Fg3
		}
		g := strings.Repeat(" ", gut+1)
		if num > 0 {
			g = fmt.Sprintf("%*d ", gut, num)
		}
		out[i] = styled.Line{Prefix: []styled.Span{{Text: g, Style: th.Fg3}}, Spans: []styled.Span{{Text: untab(l), Style: st}}, Item: f.Path, Src: max(src, 1)}
	}
	// A run of removed lines then added ones: the i-th of each is a pair.
	for i := 0; i < len(h.Lines); {
		if h.Lines[i][0] != '-' {
			i++
			continue
		}
		d := i
		for i < len(h.Lines) && h.Lines[i][0] == '-' {
			i++
		}
		p := i
		for i < len(h.Lines) && h.Lines[i][0] == '+' {
			i++
		}
		for k := 0; k < min(p-d, i-p); k++ {
			if o, n, ok := WordDiff(th, untab(h.Lines[d+k][1:]), untab(h.Lines[p+k][1:])); ok {
				out[d+k].Spans = append([]styled.Span{{Text: "-", Style: th.DiffDelete}}, o...)
				out[p+k].Spans = append([]styled.Span{{Text: "+", Style: th.DiffAdd}}, n...)
			}
		}
	}
	return out
}

func untab(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// WordDiff marks the words that differ between a removed line and the line
// that replaced it: struck through in the old one, DiffText in the new.
// Lines with too little in common are not marked: every word would be.
func WordDiff(th *styled.Theme, old, new string) (o, n []styled.Span, ok bool) {
	ow, nw := words(old), words(new)
	ops := linediff.Lines(ow, nw)
	same := 0
	for _, op := range ops {
		if op.Kind == ' ' && strings.TrimSpace(op.Text) != "" {
			same += len(op.Text)
		}
	}
	if same*2 < len(strings.TrimSpace(old)) && same*2 < len(strings.TrimSpace(new)) {
		return nil, nil, false
	}
	push := func(spans []styled.Span, text string, st styled.Span) []styled.Span {
		if k := len(spans) - 1; k >= 0 && spans[k].Style == st.Style {
			spans[k].Text += text
			return spans
		}
		return append(spans, styled.Span{Text: text, Style: st.Style})
	}
	for _, op := range ops {
		switch op.Kind {
		case ' ':
			o = push(o, op.Text, styled.Span{Style: th.DiffDelete})
			n = push(n, op.Text, styled.Span{Style: th.DiffAdd})
		case '-':
			o = push(o, op.Text, styled.Span{Style: th.DiffDelete.StrikeThrough(true)})
		case '+':
			n = push(n, op.Text, styled.Span{Style: th.DiffText})
		}
	}
	return o, n, true
}

// words splits a line into words, runs of spaces and single other runes.
func words(s string) []string {
	var out []string
	kind := func(r rune) int {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			return 1
		case unicode.IsSpace(r):
			return 2
		}
		return 0
	}
	start, prev := 0, -1
	for i, r := range s {
		k := kind(r)
		if i > start && (k != prev || k == 0) {
			out = append(out, s[start:i])
			start = i
		}
		prev = k
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
