package tui

import (
	"fmt"
	"strconv"
	"strings"
)

// The sections of the diff buffer, in the order they show.
const (
	secUnstaged = iota
	secStaged
	secUntracked
)

var secNames = [...]string{"Unstaged", "Staged", "Untracked"}

// gitView is the diff buffer: the project's work tree as git sees it,
// every file's diff inline under its name, as fugitive's status with = open
// on each file.
type gitView struct {
	st  gitStatus
	err string
	// rows say what each line of the buffer is, by its index.
	rows []gitRow
	// folded are the files whose diff = closed, by section and path.
	folded map[string]bool
	// thread is the session ga writes to: the one whose chat :diff was
	// opened from.
	thread string
}

// gitRow is what a line of the diff buffer shows. hunk is -1 on the
// file's own line, line is -1 on a hunk's header.
type gitRow struct {
	sec, file, hunk, line int
}

const gitDiffName = "neoharness://diff"

// openGitDiff is :diff: the work tree of the project, in the window.
func (a *App) openGitDiff() {
	b, ok := a.bufs[gitDiffName]
	if !ok {
		b = newBuffer(gitDiffName, KindGit)
		b.git = &gitView{folded: map[string]bool{}}
		a.bufs[gitDiffName] = b
	}
	if a.cur.Buf.Kind == KindChat {
		b.git.thread = a.cur.Buf.Thread
	}
	if a.cur.Buf != b {
		a.showBuf(a.cur, b)
		a.cur.Follow = false
	}
	a.refreshGit(false)
}

// gitBuf is the diff buffer if a window shows it.
func (a *App) gitBuf() *Buffer {
	b := a.bufs[gitDiffName]
	if b == nil {
		return nil
	}
	for _, w := range a.root.windows() {
		if w.Buf == b {
			return b
		}
	}
	return nil
}

// refreshGit reads git now and draws the buffer again. Each window keeps its
// cursor on the same line of the same file (anchor); after an action, it
// keeps the row, so it lands on what follows the line that left.
func (a *App) refreshGit(anchor bool) {
	b := a.bufs[gitDiffName]
	if b == nil {
		return
	}
	st, err := readStatus(a.dir)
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
			p.fromFile = w.Cur - g.fileRow(p.row.sec, p.row.file)
		}
		places = append(places, p)
	}
	g.st, g.err = st, ""
	if err != nil {
		g.st, g.err = gitStatus{}, err.Error()
	}
	a.renderGit(b)
	for _, p := range places {
		to := p.w.Cur
		if anchor && p.path != "" {
			if fi := g.find(p.row.sec, p.path); fi >= 0 {
				start := g.fileRow(p.row.sec, fi)
				to = start + min(p.fromFile, g.fileRows(p.row.sec, fi)-1)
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

// fileRow is the row of a file's own line; fileRows how many rows it and
// its diff take.
func (g *gitView) fileRow(sec, file int) int {
	for i, r := range g.rows {
		if r.sec == sec && r.file == file {
			return i
		}
	}
	return 0
}

func (g *gitView) fileRows(sec, file int) int {
	n := 0
	for _, r := range g.rows {
		if r.sec == sec && r.file == file {
			n++
		}
	}
	return max(n, 1)
}

func foldKey(sec int, path string) string { return strconv.Itoa(sec) + "\x00" + path }

// renderGit lays the status out: the branch, then each section that has
// files, each file with its diff unless folded.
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
	if g.err != "" {
		add(Line{Spans: []Span{{g.err, th.Alert}}}, none)
		b.SetLines(lines)
		g.rows = rows
		return
	}
	head := g.st.Head
	if head == "" || head == "(detached)" {
		head = "detached"
	}
	add(Line{Spans: []Span{{"head ", th.Fg3}, {head, th.Fg}}}, none)
	empty := true
	for sec := range secNames {
		fs := g.section(sec)
		if len(fs) == 0 {
			continue
		}
		empty = false
		add(Line{}, none)
		add(Line{Spans: []Span{{fmt.Sprintf("%s (%d)", secNames[sec], len(fs)), th.Fg2}}}, gitRow{sec: sec, file: -1, hunk: -1, line: -1})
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
			add(Line{Spans: spans, Item: f.Path, Src: firstLine(f)}, fr)
			if g.folded[foldKey(sec, f.Path)] {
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
					add(l, gitRow{sec: sec, file: fi, hunk: hi, line: li})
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
	return out
}

func untab(s string) string { return strings.ReplaceAll(s, "\t", "    ") }
