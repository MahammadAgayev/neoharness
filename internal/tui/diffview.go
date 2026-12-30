package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/MahammadAgayev/neoharness/internal/linediff"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// The sections of the diff buffer, in the order they show.
const (
	secUnstaged = iota
	secStaged
	secUntracked
)

var secNames = [...]string{"Unstaged", "Staged", "Untracked"}

// Stage is :stage: the project's work tree as git sees it,
// as fugitive's status: a line per file, and = shows its diff inline.
type Stage struct {
	Scratch
	st  gitStatus
	err string
	// rows say what each line of the buffer is, by its index.
	rows []gitRow
	// open are the files whose diff shows, by section and path.
	open map[string]bool
}

// gitRow is what a line of the buffer shows. hunk is -1 on the file's own
// line, line is -1 on a hunk's header.
type gitRow struct{ sec, file, hunk, line int }

const stageName = "neoharness://stage"

// openStage is :stage: the work tree as git sees it, to stage from.
func (a *App) openStage() {
	b, ok := a.bufs[stageName]
	if !ok {
		b = newBuffer(stageName, KindGit, &Stage{open: map[string]bool{}})
		a.bufs[stageName] = b
	}
	anchor := a.cur.Buf == b
	if !anchor {
		a.showBuf(a.cur, b)
		a.cur.Follow = false
	}
	a.refreshGit(anchor)
	// On the first file, so the first key has something to act on.
	if changes := b.Changes(); !ok && len(changes) > 0 {
		a.cur.Cur = changes[0]
	}
}

// refreshGit reads git now and draws the buffer again. Each window keeps its
// cursor on the same line of the same file (anchor); after an action, it
// keeps the row, so it lands on what follows the line that left.
func (a *App) refreshGit(anchor bool) {
	b := a.bufs[stageName]
	if b == nil {
		return
	}
	st, err := readStatus(a.dir)
	a.setGitStatus(b, st, err, anchor)
}

func (a *App) setGitStatus(b *Buffer, st gitStatus, err error, anchor bool) {
	g := b.stage()
	type place struct {
		w        *Window
		row      gitRow
		path     string
		fromFile int
	}
	var places []place
	for _, w := range a.root.windows() {
		if w.Buf != b || w.Cur >= len(g.rows) {
			continue
		}
		p := place{w: w, row: g.rows[w.Cur]}
		if f := g.file(p.row); f != nil {
			p.path = f.Path
			p.fromFile = w.Cur - g.fileRow(p.row.sec, p.row.file)
		}
		places = append(places, p)
	}
	g.st, g.err = st, ""
	if err != nil {
		g.st, g.err = gitStatus{}, err.Error()
	}
	g.draw(a.th)
	for _, p := range places {
		to := p.w.Cur
		if anchor && p.path != "" {
			if fi := g.find(p.row.sec, p.path); fi >= 0 {
				to = g.fileRow(p.row.sec, fi)
				for n := 0; n < p.fromFile && to+1 < len(g.rows); n++ {
					if r := g.rows[to+1]; r.sec != p.row.sec || r.file != fi {
						break
					}
					to++
				}
			}
		}
		to = max(min(to, len(g.rows)-1), 0)
		// A Visual selection moves with the lines it covers.
		if p.w.vmode != 0 {
			p.w.vLine = max(min(p.w.vLine+to-p.w.Cur, len(g.rows)-1), 0)
		}
		p.w.Top = max(p.w.Top+to-p.w.Cur, 0)
		p.w.Cur = to
		a.clampCol(p.w)
	}
}

func (g *Stage) section(sec int) []gitFile {
	switch sec {
	case secUnstaged:
		return g.st.Unstaged
	case secStaged:
		return g.st.Staged
	case secUntracked:
		return g.st.Untracked
	}
	return nil
}

func (g *Stage) file(r gitRow) *gitFile {
	fs := g.section(r.sec)
	if r.file < 0 || r.file >= len(fs) {
		return nil
	}
	return &fs[r.file]
}

func (g *Stage) find(sec int, path string) int {
	for i, f := range g.section(sec) {
		if f.Path == path {
			return i
		}
	}
	return -1
}

// fileRow is the row of a file's own line.
func (g *Stage) fileRow(sec, file int) int {
	for i, r := range g.rows {
		if r.sec == sec && r.file == file {
			return i
		}
	}
	return 0
}

func foldKey(sec int, path string) string { return strconv.Itoa(sec) + "\x00" + path }

// draw lays the status out: the branch, then each section that has
// files, each file with its diff if open.
func (g *Stage) draw(th *styled.Theme) {
	in := []styled.Span{{Text: " ", Style: th.Fg}}
	none := gitRow{sec: -1, file: -1, hunk: -1, line: -1}
	var lines []styled.Line
	var rows []gitRow
	g.changes = nil
	add := func(l styled.Line, r gitRow) {
		l.Prefix = append(append([]styled.Span{}, in...), l.Prefix...)
		lines, rows = append(lines, l), append(rows, r)
	}
	if g.err != "" {
		add(styled.Line{Spans: []styled.Span{{Text: g.err, Style: th.Alert}}}, none)
		g.lines = lines
		g.rows = rows
		return
	}
	head := g.st.Head
	if head == "" || head == "(detached)" {
		head = "detached"
	}
	add(styled.Line{Spans: []styled.Span{{Text: "head ", Style: th.Fg3}, {Text: head, Style: th.Fg}}}, none)
	empty := true
	for sec := range secNames {
		fs := g.section(sec)
		if len(fs) == 0 {
			continue
		}
		empty = false
		add(styled.Line{}, none)
		add(styled.Line{Spans: []styled.Span{{Text: fmt.Sprintf("%s (%d)", secNames[sec], len(fs)), Style: th.Fg2}}}, gitRow{sec: sec, file: -1, hunk: -1, line: -1})
		for fi, f := range fs {
			fr := gitRow{sec: sec, file: fi, hunk: -1, line: -1}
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
			if f.isConflict() {
				spans = append(spans, styled.Span{Text: "  conflict", Style: th.Wait})
			}
			add(styled.Line{Spans: spans, Item: f.Path, Src: firstLine(f)}, fr)
			if !g.open[foldKey(sec, f.Path)] {
				continue
			}
			gut := gutterWidth(f)
			for hi, h := range f.Hunks {
				if hi > 0 {
					g.changes = append(g.changes, len(lines))
				}
				add(styled.Line{Prefix: []styled.Span{{Text: strings.Repeat(" ", gut+1), Style: th.Fg}}, Spans: []styled.Span{{Text: h.Header, Style: th.Fg3}}, Item: f.Path, Src: max(h.NewStart, 1)},
					gitRow{sec: sec, file: fi, hunk: hi, line: -1})
				for li, l := range hunkLines(th, f, h, gut) {
					add(l, gitRow{sec: sec, file: fi, hunk: hi, line: li})
				}
			}
		}
	}
	if empty {
		add(styled.Line{}, none)
		add(styled.Line{Spans: []styled.Span{{Text: "nothing changed", Style: th.Fg3}}}, none)
	}
	g.lines = lines
	g.rows = rows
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
	if f.isConflict() {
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
			if o, n, ok := wordDiff(th, untab(h.Lines[d+k][1:]), untab(h.Lines[p+k][1:])); ok {
				out[d+k].Spans = append([]styled.Span{{Text: "-", Style: th.DiffDelete}}, o...)
				out[p+k].Spans = append([]styled.Span{{Text: "+", Style: th.DiffAdd}}, n...)
			}
		}
	}
	return out
}

func untab(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// wordDiff marks the words that differ between a removed line and the line
// that replaced it: struck through in the old one, DiffText in the new.
// Lines with too little in common are not marked: every word would be.
func wordDiff(th *styled.Theme, old, new string) (o, n []styled.Span, ok bool) {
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

// gitHere is the diff buffer and the row under the cursor, or a notice.
func (a *App) gitHere() (*Stage, gitRow, bool) {
	b := a.cur.Buf
	if b.stage() == nil {
		a.notify("not in :stage", a.th.Fg3)
		return nil, gitRow{}, false
	}
	g := b.stage()
	if a.cur.Cur >= len(g.rows) || g.rows[a.cur.Cur].sec < 0 {
		a.notify("no file here", a.th.Fg3)
		return nil, gitRow{}, false
	}
	return g, g.rows[a.cur.Cur], true
}

// Fold ops are fugitive's = > and <: toggle, show or hide a file's diff.
const (
	foldToggle = iota
	foldOpen
	foldClose
)

// gitFold shows or hides the diff of the file under the cursor; on a
// section's heading, of each file in it.
func (a *App) gitFold(op int) {
	g, r, ok := a.gitHere()
	if !ok {
		return
	}
	fs, at := g.section(r.sec), g.fileRow(r.sec, r.file)
	if r.file >= 0 {
		fs = fs[r.file : r.file+1]
	} else {
		at = a.cur.Cur
	}
	show := op == foldOpen
	if op == foldToggle {
		show = false
		for _, f := range fs {
			show = show || !g.open[foldKey(r.sec, f.Path)]
		}
	}
	for _, f := range fs {
		k := foldKey(r.sec, f.Path)
		if show {
			g.open[k] = true
		} else {
			delete(g.open, k)
		}
	}
	g.draw(a.th)
	a.cur.Cur = at
	a.clampCol(a.cur)
}
