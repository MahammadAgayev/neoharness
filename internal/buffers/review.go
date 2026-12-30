package buffers

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Review is :diff: what changed in the folder since a base, one chunk at a
// time. The base is what a remote has, so it shows the work that is not
// pushed yet, whether an agent committed it or not.
type Review struct {
	Scratch
	// Base is the argument of :diff; empty for what is not pushed.
	Base  string
	files []gitFile
	// since says what the changes are compared with.
	since  string
	Chunks []chunk
	At     int
	// Session is the one whose chat :diff was opened from.
	Session string
	// prefix is the project's folder in its repository, and up the way from
	// it to the repository's root: git names files from the root.
	prefix, up string
}

// chunk is a hunk of a file; hunk is -1 for a file with no text to show, as
// a binary one.
type chunk struct{ file, hunk int }

// EmptyTree is git's tree with no files: the base of a first commit.
const EmptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Read fills the review from git.
func (v *Review) Read(dir string) error {
	var err error
	if v.prefix, err = gitLine(dir, "rev-parse", "--show-prefix"); err != nil {
		return err
	}
	v.up, _ = gitLine(dir, "rev-parse", "--show-cdup")
	rev, since, err := reviewBase(dir, v.Base)
	if err != nil {
		return err
	}
	v.since = since
	out, err := Git(dir, "", append(slices.Clone(DiffArgs), rev, "--")...)
	if err != nil {
		return err
	}
	v.files = parseDiff(out)
	root := dir
	if v.up != "" {
		root = dir + "/" + v.up
	}
	out, err = Git(root, "", "ls-files", "-o", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	if out = strings.TrimSuffix(out, "\x00"); out != "" {
		v.files = append(v.files, readUntracked(root, strings.Split(out, "\x00"))...)
	}
	for fi, f := range v.files {
		if len(f.Hunks) == 0 {
			v.Chunks = append(v.Chunks, chunk{fi, -1})
		}
		for hi := range f.Hunks {
			v.Chunks = append(v.Chunks, chunk{fi, hi})
		}
	}
	return nil
}

func gitLine(dir string, args ...string) (string, error) {
	out, err := Git(dir, "", args...)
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
		return EmptyTree, "not committed", nil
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
	return EmptyTree, "not pushed", nil
}

// GoTo moves to the chunk old was at: the same lines, or, when they changed,
// the chunk of that file nearest to where they were, or what took the file's
// place. It says whether the chunk is the same.
func (v *Review) GoTo(old *Review) bool {
	if old.At >= len(old.Chunks) {
		return false
	}
	was := old.Chunks[old.At]
	path, lines, line := old.files[was.file].Path, old.chunkLines(old.At), old.start(old.At)
	best, far := -1, 0
	for i, c := range v.Chunks {
		if v.files[c.file].Path != path {
			continue
		}
		if slices.Equal(v.chunkLines(i), lines) {
			v.At = i
			return true
		}
		if d := max(v.start(i)-line, line-v.start(i)); best < 0 || d < far {
			best, far = i, d
		}
	}
	if best < 0 {
		best = max(min(old.At, len(v.Chunks)-1), 0)
	}
	v.At = best
	return false
}

func (v *Review) chunkLines(i int) []string {
	if c := v.Chunks[i]; c.hunk >= 0 {
		return v.files[c.file].Hunks[c.hunk].Lines
	}
	return nil
}

func (v *Review) start(i int) int {
	if c := v.Chunks[i]; c.hunk >= 0 {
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

// Draw makes the lines of the chunk; first is the line of its first change.
func (v *Review) Draw(th *styled.Theme) (first int) {
	v.wraps = true
	in := styled.Span{Text: " ", Style: th.Fg}
	if len(v.Chunks) == 0 {
		v.SetLines([]styled.Line{{Prefix: []styled.Span{in}, Spans: []styled.Span{{Text: "nothing to review", Style: th.Fg}, {Text: "  " + v.since, Style: th.Fg3}}}})
		return 0
	}
	c := v.Chunks[v.At]
	f := v.files[c.file]
	path := v.path(f)
	head := []styled.Span{{Text: path, Style: th.Fg}, {Text: fmt.Sprintf("  %d of %d", v.At+1, len(v.Chunks)), Style: th.Fg2}}
	switch {
	case f.Status == 'A' || f.Status == '?':
		head = append(head, styled.Span{Text: "  new file", Style: th.Fg3})
	case f.Status == 'D':
		head = append(head, styled.Span{Text: "  deleted", Style: th.Fg3})
	case f.IsConflict():
		head = append(head, styled.Span{Text: "  conflict", Style: th.Wait})
	}
	head = append(head, styled.Span{Text: "  " + v.since, Style: th.Fg3})
	lines := []styled.Line{{Prefix: []styled.Span{in}, Spans: head, Item: path, Src: v.start(v.At)}, {}}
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
		if p := strings.SplitN(h.Header, "@@", 3); len(p) == 3 && strings.TrimSpace(p[2]) != "" && !f.IsConflict() {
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
	v.SetLines(lines)
	return first
}

// Ref names the changed lines of chunk i, as todo.py:32-36.
func (v *Review) Ref(i int) string {
	f := v.files[v.Chunks[i].file]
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
	return LineRef(path, from, to)
}

func LineRef(path string, from, to int) string {
	from = max(from, 1)
	if to <= from {
		return path + ":" + strconv.Itoa(from)
	}
	return fmt.Sprintf("%s:%d-%d", path, from, to)
}
