package tui

import (
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Review is :diff: what changed in the folder since a base, one chunk at a
// time. The base is what a remote has, so it shows the work that is not
// pushed yet, whether an agent committed it or not.
type Review struct {
	Scratch
	// base is the argument of :diff; empty for what is not pushed.
	base  string
	files []gitFile
	// since says what the changes are compared with.
	since  string
	chunks []chunk
	at     int
	// session is the one whose chat :diff was opened from.
	session string
	// prefix is the project's folder in its repository, and up the way from
	// it to the repository's root: git names files from the root.
	prefix, up string
}

// chunk is a hunk of a file; hunk is -1 for a file with no text to show, as
// a binary one.
type chunk struct{ file, hunk int }

const reviewName = "neoharness://review"

// emptyTree is git's tree with no files: the base of a first commit.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// openReview is :diff [base]: it reads git and shows the chunk you were at.
func (a *App) openReview(base string) {
	b, ok := a.bufs[reviewName]
	if !ok {
		b = newBuffer(reviewName, KindReview, &Review{})
		a.bufs[reviewName] = b
	}
	next := &Review{base: base, session: b.review().session}
	if a.cur.Buf.Kind == KindChat {
		next.session = a.cur.Buf.Session
	}
	if err := next.read(a.dir); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	same := false
	if base == b.review().base {
		same = next.goTo(b.review())
	}
	b.Content = next
	if a.cur.Buf != b {
		a.showBuf(a.cur, b)
	}
	a.renderReview(b, same)
}

// read fills the review from git.
func (v *Review) read(dir string) error {
	var err error
	if v.prefix, err = gitLine(dir, "rev-parse", "--show-prefix"); err != nil {
		return err
	}
	v.up, _ = gitLine(dir, "rev-parse", "--show-cdup")
	rev, since, err := reviewBase(dir, v.base)
	if err != nil {
		return err
	}
	v.since = since
	out, err := git(dir, "", append(slices.Clone(diffArgs), rev, "--")...)
	if err != nil {
		return err
	}
	v.files = parseDiff(out)
	root := dir
	if v.up != "" {
		root = dir + "/" + v.up
	}
	out, err = git(root, "", "ls-files", "-o", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	if out = strings.TrimSuffix(out, "\x00"); out != "" {
		v.files = append(v.files, readUntracked(root, strings.Split(out, "\x00"))...)
	}
	for fi, f := range v.files {
		if len(f.Hunks) == 0 {
			v.chunks = append(v.chunks, chunk{fi, -1})
		}
		for hi := range f.Hunks {
			v.chunks = append(v.chunks, chunk{fi, hi})
		}
	}
	return nil
}

func gitLine(dir string, args ...string) (string, error) {
	out, err := git(dir, "", args...)
	return strings.TrimSpace(out), err
}

func revParse(dir, rev string) (string, bool) {
	out, err := gitLine(dir, "rev-parse", "--verify", "-q", rev+"^{commit}")
	return out, err == nil && out != ""
}

// reviewBase is the commit to compare with, and what to call it: where the
// branch left base, or without one the last commit that a remote has.
func reviewBase(dir, base string) (rev, since string, err error) {
	if base != "" {
		if _, ok := revParse(dir, base); !ok {
			return "", "", fmt.Errorf("no commit or branch %s", base)
		}
		if at, err := gitLine(dir, "merge-base", "HEAD", base); err == nil {
			return at, "since " + base, nil
		}
		return base, "since " + base, nil
	}
	if _, ok := revParse(dir, "HEAD"); !ok {
		return emptyTree, "not committed", nil
	}
	if ref, _ := gitLine(dir, "for-each-ref", "--count=1", "refs/remotes"); ref == "" {
		return "HEAD", "not committed", nil
	}
	n, err := gitLine(dir, "rev-list", "--count", "--first-parent", "HEAD", "--not", "--remotes")
	if err != nil {
		return "", "", err
	}
	if at, ok := revParse(dir, "HEAD~"+n); ok {
		return at, "not pushed", nil
	}
	return emptyTree, "not pushed", nil
}

// goTo moves to the chunk old was at: the same lines, or, when they changed,
// the chunk of that file nearest to where they were, or what took the file's
// place. It says whether the chunk is the same.
func (v *Review) goTo(old *Review) bool {
	if old.at >= len(old.chunks) {
		return false
	}
	was := old.chunks[old.at]
	path, lines, line := old.files[was.file].Path, old.chunkLines(old.at), old.start(old.at)
	best, far := -1, 0
	for i, c := range v.chunks {
		if v.files[c.file].Path != path {
			continue
		}
		if slices.Equal(v.chunkLines(i), lines) {
			v.at = i
			return true
		}
		if d := max(v.start(i)-line, line-v.start(i)); best < 0 || d < far {
			best, far = i, d
		}
	}
	if best < 0 {
		best = max(min(old.at, len(v.chunks)-1), 0)
	}
	v.at = best
	return false
}

func (v *Review) chunkLines(i int) []string {
	if c := v.chunks[i]; c.hunk >= 0 {
		return v.files[c.file].Hunks[c.hunk].Lines
	}
	return nil
}

func (v *Review) start(i int) int {
	if c := v.chunks[i]; c.hunk >= 0 {
		return v.files[c.file].Hunks[c.hunk].NewStart
	}
	return 1
}

// path is a file's path from the project's folder.
func (v *Review) path(f gitFile) string {
	if p, ok := strings.CutPrefix(f.Path, v.prefix); ok {
		return p
	}
	return v.up + f.Path
}

// draw makes the lines of the chunk; first is the line of its first change.
func (v *Review) draw(th *styled.Theme) (first int) {
	v.wraps = true
	in := styled.Span{Text: " ", Style: th.Fg}
	if len(v.chunks) == 0 {
		v.lines = []styled.Line{{Prefix: []styled.Span{in}, Spans: []styled.Span{{Text: "nothing to review", Style: th.Fg}, {Text: "  " + v.since, Style: th.Fg3}}}}
		return 0
	}
	c := v.chunks[v.at]
	f := v.files[c.file]
	path := v.path(f)
	head := []styled.Span{{Text: path, Style: th.Fg}, {Text: fmt.Sprintf("  %d of %d", v.at+1, len(v.chunks)), Style: th.Fg2}}
	switch {
	case f.Status == 'A' || f.Status == '?':
		head = append(head, styled.Span{Text: "  new file", Style: th.Fg3})
	case f.Status == 'D':
		head = append(head, styled.Span{Text: "  deleted", Style: th.Fg3})
	case f.isConflict():
		head = append(head, styled.Span{Text: "  conflict", Style: th.Wait})
	}
	head = append(head, styled.Span{Text: "  " + v.since, Style: th.Fg3})
	lines := []styled.Line{{Prefix: []styled.Span{in}, Spans: head, Item: path, Src: v.start(v.at)}, {}}
	if c.hunk < 0 {
		why := "no text to show"
		if f.Binary {
			why = "binary"
		}
		lines = append(lines, styled.Line{Prefix: []styled.Span{in}, Spans: []styled.Span{{Text: why, Style: th.Fg3}}, Item: path, Src: 1})
	} else {
		h := f.Hunks[c.hunk]
		gut := gutterWidth(f)
		// What git says the chunk is in, as a function's name.
		if p := strings.SplitN(h.Header, "@@", 3); len(p) == 3 && strings.TrimSpace(p[2]) != "" && !f.isConflict() {
			lines = append(lines, styled.Line{Prefix: []styled.Span{in, {Text: strings.Repeat(" ", gut+2), Style: th.Fg}}, Spans: []styled.Span{{Text: strings.TrimSpace(untab(p[2])), Style: th.Fg3}}, Item: path, Src: max(h.NewStart, 1)})
		}
		for i, l := range hunkLines(th, f, h, gut) {
			if first == 0 && h.Lines[i][0] != ' ' {
				first = len(lines)
			}
			l.Prefix, l.Item = append([]styled.Span{in}, l.Prefix...), path
			lines = append(lines, l)
		}
	}
	v.lines = lines
	return first
}

// renderReview draws the chunk. The windows on it go to its first change,
// unless keep says it is the chunk they already show.
func (a *App) renderReview(b *Buffer, keep bool) {
	v := b.review()
	first := v.draw(a.th)
	if len(v.chunks) == 0 {
		return
	}
	for _, w := range a.root.windows() {
		if w.Buf != b {
			continue
		}
		w.Follow = false
		if !keep {
			w.Top, w.Cur, w.Col = 0, v.rowOf(first, a.textWidth(w)), 0
		}
		w.Cur = min(w.Cur, a.lineCount(w)-1)
		a.clampCol(w)
	}
}

// reviewMove is ]c and [c in :diff: the next or the previous chunk.
func (a *App) reviewMove(d int) {
	b := a.cur.Buf
	v := b.review()
	to := max(min(v.at+d, len(v.chunks)-1), 0)
	if to == v.at || len(v.chunks) == 0 {
		where := "the last chunk"
		if d < 0 {
			where = "the first chunk"
		}
		if len(v.chunks) == 0 {
			where = "nothing to review"
		}
		a.notify(where, a.th.Fg3)
		return
	}
	v.at = to
	a.renderReview(b, false)
}

// askAboutChunk is ga in :diff: the place of the chunk, or of the Visual
// lines, goes into the prompt of the session, and you write what to change.
func (a *App) askAboutChunk() {
	w := a.cur
	if w.Buf.Kind != KindReview || len(w.Buf.review().chunks) == 0 {
		a.notify("no chunk here", a.th.Fg3)
		return
	}
	v := w.Buf.review()
	ref := v.ref(v.at)
	if a.mode == modeVisual {
		ls := a.rows(w)
		from, to := ls[min(w.vLine, w.Cur)], ls[max(w.vLine, w.Cur)]
		if from.Src > 0 {
			ref = lineRef(from.Item, from.Src, to.Src)
		}
		a.mode, w.vmode = modeNormal, 0
	}
	to := v.session
	if s, ok := a.sessions[to]; !ok || s.State == protocol.StateResolved {
		to = a.lastSession()
	}
	if s, ok := a.sessions[to]; !ok || s.State == protocol.StateResolved {
		a.notify("no open session", a.th.Alert)
		return
	}
	a.showSession(to)
	p := a.cur.Buf.Prompt()
	p.save()
	p.toEnd()
	if t := p.Text(); t != "" && !strings.HasSuffix(t, "\n") {
		p.insertText("\n")
	}
	p.insertText(ref + " ")
	a.toInsert(a.cur)
	a.fetchCompletions(a.cur.Buf, "")
}

// ref names the changed lines of chunk i, as todo.py:32-36.
func (v *Review) ref(i int) string {
	f := v.files[v.chunks[i].file]
	path := v.path(f)
	ls := v.chunkLines(i)
	if len(ls) == 0 || f.Status == 'D' {
		return path
	}
	from, to, n := 0, 0, v.start(i)
	for _, l := range ls {
		if l[0] == '+' || l[0] == '-' {
			if from == 0 {
				from = n
			}
			// A removed line has no number of its own: it was before n.
			if to = max(to, n); l[0] == '-' {
				continue
			}
		}
		if l[0] == '+' || l[0] == ' ' {
			n++
		}
	}
	return lineRef(path, from, to)
}

func lineRef(path string, from, to int) string {
	from = max(from, 1)
	if to <= from {
		return path + ":" + strconv.Itoa(from)
	}
	return fmt.Sprintf("%s:%d-%d", path, from, to)
}

// openChunkFile is <CR> and gf in :diff: the file at the line, in your editor.
func (a *App) openChunkFile(l styled.Line) {
	if l.Item == "" {
		a.notify("no file on this line", a.th.Fg3)
		return
	}
	a.editAt(l.Item, max(l.Src, 1))
	a.openReview(a.cur.Buf.review().base)
}

// diffBases are what :diff <Tab> offers.
func (a *App) diffBases() []string {
	out, err := exec.Command("git", "-C", a.dir, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/remotes", "refs/tags").Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}
