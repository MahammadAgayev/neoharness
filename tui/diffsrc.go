package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// diffSrc is what a diff buffer shows other than the work tree: a commit, a
// range, a branch against its parent in the stack, or a pull request.
type diffSrc struct {
	// spec is the argument of :diff that names it.
	spec string
	// label names it on the first line; base and head on the second.
	label, base, head string
	// args go after git diff.
	args []string
	// headRev is the commit the files are read at, for gf.
	headRev string
	// guessed says the base is a guess from the branches, not a fact.
	guessed bool
	pr      *ghPR
}

// ghPR is a pull request as gh --json gives it.
type ghPR struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	HeadRefName    string `json:"headRefName"`
	BaseRefName    string `json:"baseRefName"`
	HeadRefOid     string `json:"headRefOid"`
	BaseRefOid     string `json:"baseRefOid"`
	ReviewDecision string `json:"reviewDecision"`
	Checks         []struct {
		Name       string `json:"name"`
		Context    string `json:"context"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		State      string `json:"state"`
	} `json:"statusCheckRollup"`
}

const prFields = "number,title,url,headRefName,baseRefName,headRefOid,baseRefOid,reviewDecision,statusCheckRollup"

// emptyTree is git's tree with no files: the base of a first commit.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// errNoGh is what a pull request needs and this computer does not have.
var errNoGh = errors.New("gh not found: use :diff a..b")

// runGh runs the GitHub CLI in dir.
func runGh(dir string, args ...string) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", errNoGh
	}
	cmd := exec.Command("gh", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			first, _, _ := strings.Cut(strings.TrimSpace(string(ee.Stderr)), "\n")
			return "", errors.New("gh: " + first)
		}
		return "", err
	}
	return string(out), nil
}

type ghFunc func(dir string, args ...string) (string, error)

// readSource reads what spec names: the work tree when it is empty.
func readSource(dir, spec string, gh ghFunc) (gitStatus, error) {
	if spec == "" {
		return readStatus(dir)
	}
	src, err := resolveSrc(dir, spec, gh)
	if err != nil {
		return gitStatus{}, err
	}
	out, err := git(dir, "", append(diffArgs, src.args...)...)
	if err != nil {
		return gitStatus{}, err
	}
	return gitStatus{Range: parseDiff(out), Src: src}, nil
}

func revParse(dir, rev string) (string, bool) {
	out, err := git(dir, "", "rev-parse", "--verify", "-q", rev+"^{commit}")
	return strings.TrimSpace(out), err == nil && out != ""
}

func isBranch(dir, name string) bool {
	_, err := git(dir, "", "show-ref", "--verify", "-q", "refs/heads/"+name)
	return err == nil
}

// resolveSrc reads what a :diff argument names.
func resolveSrc(dir, spec string, gh ghFunc) (*diffSrc, error) {
	switch {
	case strings.HasPrefix(spec, "#"):
		n, err := strconv.Atoi(spec[1:])
		if err != nil {
			return nil, fmt.Errorf("not a pull request: %s", spec)
		}
		return prSrc(dir, n, gh)
	case spec == "@":
		b, err := git(dir, "", "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return nil, err
		}
		return branchSrc(dir, strings.TrimSpace(b), spec)
	case strings.Contains(spec, ".."):
		sep := ".."
		if strings.Contains(spec, "...") {
			sep = "..."
		}
		a, b, _ := strings.Cut(spec, sep)
		if a == "" {
			a = "HEAD"
		}
		if b == "" {
			b = "HEAD"
		}
		if _, ok := revParse(dir, a); !ok {
			return nil, fmt.Errorf("no commit %s", a)
		}
		head, ok := revParse(dir, b)
		if !ok {
			return nil, fmt.Errorf("no commit %s", b)
		}
		return &diffSrc{spec: spec, label: spec, base: a, head: b, args: []string{a + sep + b}, headRev: head}, nil
	case isBranch(dir, spec):
		return branchSrc(dir, spec, spec)
	}
	sha, ok := revParse(dir, spec)
	if !ok {
		return nil, fmt.Errorf("no commit, branch or range %s", spec)
	}
	parent, ok := revParse(dir, sha+"^")
	if !ok {
		parent = emptyTree
	}
	subject, _ := git(dir, "", "log", "-1", "--format=%h %s", sha)
	return &diffSrc{spec: spec, label: strings.TrimSpace(subject), base: short(parent), head: short(sha),
		args: []string{parent, sha}, headRev: sha}, nil
}

func short(sha string) string { return sha[:min(len(sha), 7)] }

// branchSrc is a branch against its parent, from the merge base, as a pull
// request shows it.
func branchSrc(dir, branch, spec string) (*diffSrc, error) {
	head, ok := revParse(dir, branch)
	if !ok {
		return nil, fmt.Errorf("no branch %s", branch)
	}
	parent, guessed := stackParent(dir, branch)
	if parent == "" {
		return nil, fmt.Errorf("%s has no parent to diff against", branch)
	}
	return &diffSrc{spec: spec, label: branch, base: parent, head: branch, args: []string{parent + "..." + branch},
		headRev: head, guessed: guessed}, nil
}

// stackParent is the branch a branch was cut from, with git alone: the one
// set in branch.<name>.neoharness-base; its upstream, when that is a local
// branch; else, a guess, the nearest local branch it contains, then main or
// master.
func stackParent(dir, branch string) (string, bool) {
	if out, err := git(dir, "", "config", "--get", "branch."+branch+".neoharness-base"); err == nil && strings.TrimSpace(out) != "" {
		return strings.TrimSpace(out), false
	}
	if out, err := git(dir, "", "rev-parse", "--abbrev-ref", branch+"@{upstream}"); err == nil {
		if up := strings.TrimSpace(out); up != branch && isBranch(dir, up) {
			return up, false
		}
	}
	trunk := ""
	for _, m := range []string{"main", "master"} {
		if isBranch(dir, m) {
			trunk = m
			break
		}
	}
	if branch == trunk {
		if out, err := git(dir, "", "rev-parse", "--abbrev-ref", branch+"@{upstream}"); err == nil {
			return strings.TrimSpace(out), true
		}
		if _, ok := revParse(dir, branch+"~1"); ok {
			return branch + "~1", true
		}
		return "", true
	}
	out, _ := git(dir, "", "for-each-ref", "--merged="+branch, "--format=%(refname:short)", "refs/heads")
	best, bestN := "", -1
	for _, c := range strings.Fields(out) {
		if c == branch {
			continue
		}
		n, err := git(dir, "", "rev-list", "--count", c+".."+branch)
		k, _ := strconv.Atoi(strings.TrimSpace(n))
		if err != nil || k == 0 {
			continue
		}
		// On a tie the trunk wins: a branch at its tip adds nothing to it.
		if bestN < 0 || k < bestN || k == bestN && c == trunk {
			best, bestN = c, k
		}
	}
	if best == "" {
		best = trunk
	}
	return best, true
}

// prSrc is pull request n: its base and head from gh, the commits fetched
// when this clone does not have them.
func prSrc(dir string, n int, gh ghFunc) (*diffSrc, error) {
	out, err := gh(dir, "pr", "view", strconv.Itoa(n), "--json", prFields)
	if err != nil {
		return nil, err
	}
	var pr ghPR
	if err := json.Unmarshal([]byte(out), &pr); err != nil {
		return nil, fmt.Errorf("gh pr view: %v", err)
	}
	_, hasHead := revParse(dir, pr.HeadRefOid)
	_, hasBase := revParse(dir, pr.BaseRefOid)
	if !hasHead || !hasBase {
		// Into FETCH_HEAD only: no branch of the person's moves.
		if _, err := git(dir, "", "fetch", "-q", "--no-tags", prRemote(dir, pr.URL), fmt.Sprintf("pull/%d/head", n), pr.BaseRefName); err != nil {
			return nil, fmt.Errorf("fetch #%d: %v", n, err)
		}
	}
	return &diffSrc{spec: "#" + strconv.Itoa(n), label: fmt.Sprintf("#%d %s", n, pr.Title), base: pr.BaseRefName, head: pr.HeadRefName,
		args: []string{pr.BaseRefOid + "..." + pr.HeadRefOid}, headRev: pr.HeadRefOid, pr: &pr}, nil
}

// prRemote is the remote of the repository a pull request is in, as a fork
// clone calls it upstream: the one whose URL names its owner and name;
// origin when none does.
func prRemote(dir, url string) string {
	repo, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://"), "/pull/")
	if _, path, ok := strings.Cut(repo, "/"); ok {
		out, _ := git(dir, "", "remote", "-v")
		for _, l := range strings.Split(out, "\n") {
			f := strings.Fields(l)
			if len(f) >= 2 && strings.HasSuffix(strings.TrimSuffix(f[1], ".git"), "/"+path) || len(f) >= 2 && strings.HasSuffix(strings.TrimSuffix(f[1], ".git"), ":"+path) {
				return f[0]
			}
		}
	}
	return "origin"
}

// ci sums a pull request's checks up: a failed one by name, else running,
// else ok; empty when it has none.
func (pr *ghPR) ci() (string, bool) {
	if pr == nil || len(pr.Checks) == 0 {
		return "", false
	}
	running := false
	for _, c := range pr.Checks {
		name := c.Name
		if name == "" {
			name = c.Context
		}
		switch {
		case slices.Contains([]string{"FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE"}, c.Conclusion),
			c.State == "FAILURE" || c.State == "ERROR":
			return "ci fail (" + name + ")", true
		case c.Status != "" && c.Status != "COMPLETED", c.State == "PENDING" || c.State == "EXPECTED":
			running = true
		}
	}
	if running {
		return "ci running", false
	}
	return "ci ok", false
}

// review is a pull request's review decision in words.
func (pr *ghPR) review() string {
	if pr == nil {
		return ""
	}
	switch pr.ReviewDecision {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes requested"
	case "REVIEW_REQUIRED":
		return "review required"
	}
	return ""
}

// stackEntry is a branch of the stack: spec opens its diff.
type stackEntry struct {
	spec, label, head, base string
	pr                      *ghPR
}

// readStack lists the stack, each branch after its parent: the person's
// open pull requests when gh has some, else the local branches and the
// parents stackParent guesses.
func readStack(dir string, gh ghFunc) ([]stackEntry, error) {
	var es []stackEntry
	out, err := gh(dir, "pr", "list", "--author", "@me", "--state", "open", "--limit", "100", "--json", prFields)
	var prs []ghPR
	if err == nil {
		err = json.Unmarshal([]byte(out), &prs)
	}
	if err == nil && len(prs) > 0 {
		for i := range prs {
			p := &prs[i]
			es = append(es, stackEntry{spec: "#" + strconv.Itoa(p.Number), label: fmt.Sprintf("#%d %s", p.Number, p.Title), head: p.HeadRefName, base: p.BaseRefName, pr: p})
		}
	} else {
		// No gh, no pull request, or gh fails (offline, not a GitHub
		// clone): git alone.
		refs, err := git(dir, "", "for-each-ref", "--format=%(refname:short)", "refs/heads")
		if err != nil {
			return nil, err
		}
		for _, b := range strings.Fields(refs) {
			if b == "main" || b == "master" {
				continue
			}
			parent, _ := stackParent(dir, b)
			es = append(es, stackEntry{spec: b, label: b, head: b, base: parent})
		}
	}
	return chainStack(es), nil
}

// chainStack orders the entries so each comes after the one it is based on:
// each root, then what is stacked on it, depth first.
func chainStack(es []stackEntry) []stackEntry {
	heads := map[string]bool{}
	for _, e := range es {
		heads[e.head] = true
	}
	var out []stackEntry
	var walk func(base string)
	seen := map[string]bool{}
	walk = func(base string) {
		for _, e := range es {
			if e.base == base && !seen[e.spec] {
				seen[e.spec] = true
				out = append(out, e)
				walk(e.head)
			}
		}
	}
	for _, e := range es {
		if !heads[e.base] && !seen[e.spec] {
			seen[e.spec] = true
			out = append(out, e)
			walk(e.head)
		}
	}
	for _, e := range es {
		if !seen[e.spec] {
			out = append(out, e)
		}
	}
	return out
}
