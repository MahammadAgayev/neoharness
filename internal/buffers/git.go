package buffers

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// gitFile is one file in a diff: its header lines, from diff --git to +++,
// which a patch of some of its lines starts with, and its hunks.
type gitFile struct {
	Path string
	// Status is M, A, D, ? (untracked) or U (a merge conflict).
	Status         byte
	Binary         bool
	Added, Removed int
	header         []string
	Hunks          []gitHunk
}

// gitHunk is one @@ hunk; each line keeps its ' ', '+', '-' or '\' prefix.
type gitHunk struct {
	Header             string
	OldStart, NewStart int
	Lines              []string
}

// GitStatus is the work tree of the project: its branch and what changed,
// not yet staged, staged, and not tracked.
type GitStatus struct {
	Head                        string
	Unstaged, Staged, Untracked []gitFile
}

// maxUntrackedDiff bounds the new files whose text shows: a build folder
// that is not ignored would make the view slow.
const (
	maxUntrackedDiff  = 50
	maxUntrackedBytes = 512 << 10
)

// Git runs git in dir. The output of a failed command is its error.
// GIT_OPTIONAL_LOCKS=0 keeps a status from taking the index lock that an
// agent's own git command may need at the same time.
func Git(dir, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		// git diff --no-index exits 1 when the files differ.
		if errors.As(err, &ee) && ee.ExitCode() == 1 && len(args) > 0 && args[0] == "diff" {
			return out.String(), nil
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		first, _, _ := strings.Cut(msg, "\n")
		return out.String(), errors.New(strings.TrimPrefix(first, "fatal: "))
	}
	return out.String(), nil
}

// DiffArgs make git's output the same whatever the person's git config says.
var DiffArgs = []string{"diff", "--no-color", "--no-ext-diff", "--no-renames", "-U3", "--src-prefix=a/", "--dst-prefix=b/"}

// ReadStatus reads the project's changes: its git commands run at once.
func ReadStatus(dir string) (GitStatus, error) {
	var st GitStatus
	var porcelain, unstaged, staged string
	var errs [3]error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		porcelain, errs[0] = Git(dir, "", "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=normal")
	}()
	go func() { defer wg.Done(); unstaged, errs[1] = Git(dir, "", DiffArgs...) }()
	go func() { defer wg.Done(); staged, errs[2] = Git(dir, "", append(DiffArgs, "--cached")...) }()
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return st, err
		}
	}
	var untracked []string
	for _, e := range strings.Split(porcelain, "\x00") {
		switch {
		case strings.HasPrefix(e, "# branch.head "):
			st.Head = strings.TrimPrefix(e, "# branch.head ")
		case strings.HasPrefix(e, "? "):
			untracked = append(untracked, e[2:])
		}
	}
	st.Unstaged, st.Staged = parseDiff(unstaged), parseDiff(staged)
	st.Untracked = readUntracked(dir, untracked)
	return st, nil
}

// readUntracked is the new files as diffs that add them.
func readUntracked(dir string, paths []string) []gitFile {
	files := make([]gitFile, len(paths))
	var uw sync.WaitGroup
	for i, p := range paths {
		files[i] = gitFile{Path: p, Status: '?'}
		info, err := os.Stat(filepath.Join(dir, p))
		if i >= maxUntrackedDiff || err != nil || info.IsDir() || info.Size() > maxUntrackedBytes {
			continue
		}
		uw.Add(1)
		go func() {
			defer uw.Done()
			out, err := Git(dir, "", append(DiffArgs, "--no-index", "--", os.DevNull, p)...)
			if fs := parseDiff(out); err == nil && len(fs) == 1 {
				fs[0].Path, fs[0].Status = p, '?'
				files[i] = fs[0]
			}
		}()
	}
	uw.Wait()
	return files
}

// parseDiff reads git diff's output.
func parseDiff(out string) []gitFile {
	var files []gitFile
	var f *gitFile
	var h *gitHunk
	for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if h != nil && (l == "" || strings.ContainsRune(" +-\\", rune(l[0]))) && !f.IsConflict() {
			if l == "" {
				l = " "
			}
			h.Lines = append(h.Lines, l)
			switch l[0] {
			case '+':
				f.Added++
			case '-':
				f.Removed++
			}
			continue
		}
		switch {
		case strings.HasPrefix(l, "diff --git "), strings.HasPrefix(l, "diff --cc "), strings.HasPrefix(l, "diff --combined "):
			files = append(files, gitFile{Status: 'M'})
			f, h = &files[len(files)-1], nil
			if strings.HasPrefix(l, "diff --git ") {
				if i := strings.LastIndex(l, " b/"); i >= 0 {
					f.Path = l[i+3:]
				}
			} else {
				f.Status = 'U'
				f.Path = l[strings.LastIndex(l, " ")+1:]
			}
			f.header = append(f.header, l)
		case f == nil:
		case f.IsConflict():
			// A combined diff of a conflict shows, but no part of it stages.
			if strings.HasPrefix(l, "@@@") {
				f.Hunks = append(f.Hunks, gitHunk{Header: l})
			} else if len(f.Hunks) > 0 {
				hk := &f.Hunks[len(f.Hunks)-1]
				hk.Lines = append(hk.Lines, l)
			}
		case strings.HasPrefix(l, "@@"):
			f.Hunks = append(f.Hunks, parseHunkHeader(l))
			h = &f.Hunks[len(f.Hunks)-1]
		default:
			f.header = append(f.header, l)
			switch {
			case strings.HasPrefix(l, "new file mode"):
				f.Status = 'A'
			case strings.HasPrefix(l, "deleted file mode"):
				f.Status = 'D'
			case strings.HasPrefix(l, "Binary files"):
				f.Binary = true
			// git ends a path that has a space with a tab.
			case strings.HasPrefix(l, "+++ b/"):
				f.Path = strings.TrimSuffix(l[6:], "\t")
			case strings.HasPrefix(l, "--- a/") && f.Status == 'D':
				f.Path = strings.TrimSuffix(l[6:], "\t")
			}
		}
	}
	return files
}

func (f *gitFile) IsConflict() bool { return f.Status == 'U' }

// parseHunkHeader reads "@@ -a,b +c,d @@ context".
func parseHunkHeader(l string) gitHunk {
	h := gitHunk{Header: l}
	fields := strings.Fields(l)
	start := func(s string) int {
		s, _, _ = strings.Cut(s[1:], ",")
		n, _ := strconv.Atoi(s)
		return n
	}
	if len(fields) >= 3 {
		h.OldStart, h.NewStart = start(fields[1]), start(fields[2])
	}
	return h
}

// Patch is a patch of the lines of hunk h that keep says, for git apply
// --recount. Lines it leaves out stay as they are on the side the patch
// applies to: going forward, a removed line becomes context and an added
// one goes; in reverse, the other way. It is empty when no change is kept.
func (f gitFile) Patch(h int, keep func(i int) bool, reverse bool) string {
	hk := f.Hunks[h]
	header := f.header
	// Part of a new or deleted file is a change of a file that stays: the
	// rest of it is still there.
	if f.Status == 'A' || f.Status == 'D' {
		for i, l := range hk.Lines {
			if l[0] != ' ' && l[0] != '\\' && !keep(i) {
				header = []string{f.header[0], "--- a/" + f.Path, "+++ b/" + f.Path}
				break
			}
		}
	}
	var b strings.Builder
	for _, l := range header {
		b.WriteString(l + "\n")
	}
	b.WriteString(hk.Header + "\n")
	changed, emitted := false, false
	for i, l := range hk.Lines {
		k := l[0]
		switch {
		case k == '\\':
			if emitted {
				b.WriteString(l + "\n")
			}
			continue
		case k == ' ' || keep(i):
			changed = changed || k != ' '
		case k == '-' && !reverse || k == '+' && reverse:
			l = " " + l[1:]
		default:
			emitted = false
			continue
		}
		b.WriteString(l + "\n")
		emitted = true
	}
	if !changed {
		return ""
	}
	return b.String()
}

// apply runs git apply on a patch; cached applies it to the index.
func GitApply(dir, patch string, cached, reverse bool) error {
	args := []string{"apply", "--recount", "--whitespace=nowarn"}
	if cached {
		args = append(args, "--cached")
	}
	if reverse {
		args = append(args, "--reverse")
	}
	_, err := Git(dir, patch, append(args, "-")...)
	return err
}

// SaveDiscarded keeps a patch that X is about to drop in the repository's
// git folder, so the change can come back. It returns the file's path.
func SaveDiscarded(dir, patch, stamp string) (string, error) {
	gd, err := Git(dir, "", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	folder := filepath.Join(strings.TrimSpace(gd), "neoharness")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(folder, "discarded-"+stamp+".patch")
	return p, os.WriteFile(p, []byte(patch), 0o644)
}
