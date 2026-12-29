package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/MahammadAgayev/neoharness/internal/linediff"
)

// The sections of the diff buffer, in the order they show.
const (
	secUnstaged = iota
	secStaged
	secUntracked
	// secRange is the files of a commit, a range or a pull request.
	secRange
)

var secNames = [...]string{"Unstaged", "Staged", "Untracked", "Files"}

// gitView is the diff buffer: the project's work tree as git sees it,
// as fugitive's status: a line per file, and = shows its diff inline.
type gitView struct {
	st  gitStatus
	err string
	// rows say what each line of the buffer is, by its index.
	rows []gitRow
	// open are the files whose diff shows, by section and path.
	open map[string]bool
	// spec is the :diff argument it shows; empty for the work tree.
	spec string
	// loading says a source is read in the background, as gh is slow.
	loading bool
	// session is the one whose chat :diff was opened from.
	session string
	// comments are what ga and :comment made; draft is the lines ga took,
	// waiting for :comment's text.
	comments []*diffComment
	draft    *diffComment
	gen      int
}

// gitRow is what a line of the diff buffer shows. hunk is -1 on the
// file's own line, line is -1 on a hunk's header. A comment has the row of
// the line it is under, and comment is its index plus 1.
type gitRow struct {
	sec, file, hunk, line int
	comment               int
}

const gitDiffName = "neoharness://diff"

// evGitStatus is a diff read in the background.
type evGitStatus struct {
	gen int
	st  gitStatus
	err error
}

func (evGitStatus) When() time.Time { return time.Now() }

// openGitDiff is :diff [spec]: the work tree of the project, or what spec
// names, in the window.
func (a *App) openGitDiff(spec string) {
	b, ok := a.bufs[gitDiffName]
	if !ok {
		b = newBuffer(gitDiffName, KindGit)
		b.git = &gitView{open: map[string]bool{}}
		a.bufs[gitDiffName] = b
	}
	g := b.git
	anchor := a.cur.Buf == b && spec == g.spec
	if a.cur.Buf.Kind == KindChat {
		g.session = a.cur.Buf.Session
	}
	if a.cur.Buf != b {
		a.showBuf(a.cur, b)
		a.cur.Follow = false
	}
	if spec != g.spec {
		g.spec, g.open, g.draft = spec, map[string]bool{}, nil
		a.cur.Cur, a.cur.Top = 0, 0
	}
	a.prefetchStack()
	if !strings.HasPrefix(spec, "#") {
		a.refreshGit(anchor)
		return
	}
	// gh takes a second or more: the buffer says so, and fills in after.
	g.gen++
	if !anchor || len(g.rows) == 0 {
		g.loading = true
		a.renderGit(b)
	}
	gen, dir, gh := g.gen, a.dir, a.gh
	go func() {
		st, err := readSource(dir, spec, gh)
		a.s.PostEventWait(evGitStatus{gen: gen, st: st, err: err})
	}()
}

// refreshGit reads git now and draws the buffer again. Each window keeps its
// cursor on the same line of the same file (anchor); after an action, it
// keeps the row, so it lands on what follows the line that left.
func (a *App) refreshGit(anchor bool) {
	b := a.bufs[gitDiffName]
	if b == nil {
		return
	}
	st, err := readSource(a.dir, b.git.spec, a.gh)
	b.git.gen++
	a.setGitStatus(b, st, err, anchor)
}

func (a *App) setGitStatus(b *Buffer, st gitStatus, err error, anchor bool) {
	g := b.git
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
			for _, r := range g.rows[g.fileRow(p.row.sec, p.row.file)+1 : w.Cur+1] {
				if r.comment == 0 {
					p.fromFile++
				}
			}
		}
		places = append(places, p)
	}
	g.st, g.err, g.loading = st, "", false
	if err != nil {
		g.st, g.err = gitStatus{}, err.Error()
	}
	a.renderGit(b)
	for _, p := range places {
		to := p.w.Cur
		if anchor && p.path != "" {
			if fi := g.find(p.row.sec, p.path); fi >= 0 {
				to = g.fileRow(p.row.sec, fi)
				for i, n := to+1, 0; i < len(g.rows) && n < p.fromFile; i++ {
					r := g.rows[i]
					if r.sec != p.row.sec || r.file != fi {
						break
					}
					if r.comment == 0 {
						to, n = i, n+1
					}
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

func (g *gitView) section(sec int) []gitFile {
	switch sec {
	case secUnstaged:
		return g.st.Unstaged
	case secStaged:
		return g.st.Staged
	case secUntracked:
		return g.st.Untracked
	case secRange:
		return g.st.Range
	}
	return nil
}

func (g *gitView) file(r gitRow) *gitFile {
	fs := g.section(r.sec)
	if r.file < 0 || r.file >= len(fs) {
		return nil
	}
	return &fs[r.file]
}

func (g *gitView) find(sec int, path string) int {
	for i, f := range g.section(sec) {
		if f.Path == path {
			return i
		}
	}
	return -1
}

// fileRow is the row of a file's own line.
func (g *gitView) fileRow(sec, file int) int {
	for i, r := range g.rows {
		if r.sec == sec && r.file == file {
			return i
		}
	}
	return 0
}

func foldKey(sec int, path string) string { return strconv.Itoa(sec) + "\x00" + path }

// renderGit lays the status out: the branch, then each section that has
// files, each file with its diff if open.
func (a *App) renderGit(b *Buffer) {
	th, g := a.th, b.git
	in := []Span{{" ", th.Fg}}
	none := gitRow{sec: -1, file: -1, hunk: -1, line: -1}
	var lines []Line
	var rows []gitRow
	b.changes = nil
	add := func(l Line, r gitRow) {
		l.Prefix = append(append([]Span{}, in...), l.Prefix...)
		lines, rows = append(lines, l), append(rows, r)
	}
	switch {
	case g.loading:
		add(Line{Spans: []Span{{"reading " + g.spec + "…", th.Fg3}}}, none)
	case g.err != "":
		add(Line{Spans: []Span{{g.err, th.Alert}}}, none)
	}
	if g.loading || g.err != "" {
		b.SetLines(lines)
		g.rows = rows
		return
	}
	src := g.st.Src
	if src == nil {
		head := g.st.Head
		if head == "" || head == "(detached)" {
			head = "detached"
		}
		add(Line{Spans: []Span{{"head ", th.Fg3}, {head, th.Fg}}}, none)
	} else {
		for _, l := range a.srcHeader(src, g.st.Range) {
			add(l, none)
		}
	}
	if len(g.unsent()) > 0 {
		add(Line{Spans: []Span{{g.toSend(), th.Wait}}}, none)
	}
	under := g.commentRows()
	inFile := map[[2]int]int{}
	for r, cs := range under {
		inFile[[2]int{r.sec, r.file}] += len(cs)
	}
	empty := true
	for sec := range secNames {
		fs := g.section(sec)
		if len(fs) == 0 {
			continue
		}
		empty = false
		add(Line{}, none)
		if sec != secRange {
			add(Line{Spans: []Span{{fmt.Sprintf("%s (%d)", secNames[sec], len(fs)), th.Fg2}}}, gitRow{sec: sec, file: -1, hunk: -1, line: -1})
		}
		for fi, f := range fs {
			fr := gitRow{sec: sec, file: fi, hunk: -1, line: -1}
			b.changes = append(b.changes, len(lines))
			spans := []Span{{string(f.Status) + " ", th.Fg3}, {f.Path, th.Fg}}
			if f.Added > 0 {
				spans = append(spans, Span{fmt.Sprintf("  +%d", f.Added), th.DiffAdd})
			}
			if f.Removed > 0 {
				spans = append(spans, Span{fmt.Sprintf("  −%d", f.Removed), th.Fg3})
			}
			if f.Binary {
				spans = append(spans, Span{"  binary", th.Fg3})
			}
			if f.isConflict() {
				spans = append(spans, Span{"  conflict", th.Wait})
			}
			if n := inFile[[2]int{sec, fi}]; n > 0 && !g.open[foldKey(sec, f.Path)] {
				spans = append(spans, Span{fmt.Sprintf("  ✎ %d", n), th.Fg3})
			}
			add(Line{Spans: spans, Item: f.Path, Src: firstLine(f)}, fr)
			if !g.open[foldKey(sec, f.Path)] {
				continue
			}
			gut := gutterWidth(f)
			for hi, h := range f.Hunks {
				if hi > 0 {
					b.changes = append(b.changes, len(lines))
				}
				add(Line{Prefix: []Span{{strings.Repeat(" ", gut+1), th.Fg}}, Spans: []Span{{h.Header, th.Fg3}}, Item: f.Path, Src: max(h.NewStart, 1)},
					gitRow{sec: sec, file: fi, hunk: hi, line: -1})
				for li, l := range a.hunkLines(f, h, gut) {
					at := gitRow{sec: sec, file: fi, hunk: hi, line: li}
					add(l, at)
					for _, ci := range under[at] {
						r := at
						r.comment = ci + 1
						add(Line{Prefix: []Span{{strings.Repeat(" ", gut+1), th.Fg}}, Spans: a.commentSpans(g.comments[ci]), Item: f.Path, Src: l.Src}, r)
					}
				}
			}
		}
	}
	if empty {
		add(Line{}, none)
		add(Line{Spans: []Span{{"nothing changed", th.Fg3}}}, none)
	}
	b.SetLines(lines)
	g.rows = rows
}

// srcHeader is the top of a diff that is not the work tree: what it is,
// then its base and head, the size, and a pull request's checks and review.
func (a *App) srcHeader(src *diffSrc, fs []gitFile) []Line {
	th := a.th
	added, removed := 0, 0
	for _, f := range fs {
		added, removed = added+f.Added, removed+f.Removed
	}
	meta := []Span{{src.base + " ← " + src.head, th.Fg3},
		{fmt.Sprintf("   %d %s", len(fs), plural(len(fs), "file")), th.Fg3},
		{fmt.Sprintf("  +%d", added), th.DiffAdd}, {fmt.Sprintf("  −%d", removed), th.Fg3}}
	if src.guessed {
		meta = append(meta, Span{"   base guessed", th.Fg3})
	}
	out := []Line{{Spans: []Span{{src.label, th.Fg}}}, {Spans: meta}}
	var state []Span
	if ci, failed := src.pr.ci(); ci != "" {
		st := th.Fg3
		if failed {
			st = th.Alert
		}
		state = append(state, Span{ci, st})
	}
	if r := src.pr.review(); r != "" {
		st := th.Fg3
		if r == "changes requested" {
			st = th.Wait
		}
		if len(state) > 0 {
			state = append(state, Span{"   ", th.Fg3})
		}
		state = append(state, Span{r, st})
	}
	if len(state) > 0 {
		out = append(out, Line{Spans: state})
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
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
func (a *App) hunkLines(f gitFile, h gitHunk, gut int) []Line {
	th := a.th
	out := make([]Line, len(h.Lines))
	oldN, newN := h.OldStart, h.NewStart
	if f.isConflict() {
		for i, l := range h.Lines {
			out[i] = Line{Prefix: []Span{{strings.Repeat(" ", gut+1), th.Fg}}, Spans: []Span{{untab(l), th.Fg2}}, Item: f.Path}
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
		out[i] = Line{Prefix: []Span{{g, th.Fg3}}, Spans: []Span{{untab(l), st}}, Item: f.Path, Src: max(src, 1)}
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
			if o, n, ok := a.wordDiff(untab(h.Lines[d+k][1:]), untab(h.Lines[p+k][1:])); ok {
				out[d+k].Spans = append([]Span{{"-", th.DiffDelete}}, o...)
				out[p+k].Spans = append([]Span{{"+", th.DiffAdd}}, n...)
			}
		}
	}
	return out
}

func untab(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// wordDiff marks the words that differ between a removed line and the line
// that replaced it: struck through in the old one, DiffText in the new.
// Lines with too little in common are not marked: every word would be.
func (a *App) wordDiff(old, new string) (o, n []Span, ok bool) {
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
	th := a.th
	push := func(spans []Span, text string, st Span) []Span {
		if k := len(spans) - 1; k >= 0 && spans[k].Style == st.Style {
			spans[k].Text += text
			return spans
		}
		return append(spans, Span{text, st.Style})
	}
	for _, op := range ops {
		switch op.Kind {
		case ' ':
			o = push(o, op.Text, Span{Style: th.DiffDelete})
			n = push(n, op.Text, Span{Style: th.DiffAdd})
		case '-':
			o = push(o, op.Text, Span{Style: th.DiffDelete.StrikeThrough(true)})
		case '+':
			n = push(n, op.Text, Span{Style: th.DiffText})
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
func (a *App) gitHere() (*gitView, gitRow, bool) {
	b := a.cur.Buf
	if b.Kind != KindGit || b.git == nil {
		a.notify("not in :diff", a.th.Fg3)
		return nil, gitRow{}, false
	}
	g := b.git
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
	a.renderGit(a.cur.Buf)
	a.cur.Cur = at
	a.clampCol(a.cur)
}
