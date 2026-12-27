package tui

import (
	"os/exec"
	"slices"
	"strings"
	"time"
)

// evStack is the stack, read in the background.
type evStack struct {
	gen   int
	stack []stackEntry
	err   error
}

func (evStack) When() time.Time { return time.Now() }

// prefetchStack reads the stack in the background the first time a diff
// opens, so ]p and :stack need not wait for gh.
func (a *App) prefetchStack() {
	if a.stackRead || a.stackBusy {
		return
	}
	a.stackBusy = true
	dir, gh, gen := a.dir, a.gh, a.stackGen
	go func() {
		st, err := readStack(dir, gh)
		_ = a.s.PostEvent(evStack{gen: gen, stack: st, err: err})
	}()
}

// dropStack is :diff!: the stack is read again.
func (a *App) dropStack() {
	a.stack, a.stackRead, a.stackBusy = nil, false, false
	a.stackGen++
}

// theStack is the stack, read now if the prefetch has not come back.
func (a *App) theStack() []stackEntry {
	if !a.stackRead {
		st, err := readStack(a.dir, a.gh)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return nil
		}
		a.stack, a.stackRead, a.stackBusy = st, true, false
		a.stackGen++
	}
	return a.stack
}

// stackAt is the index in the stack of what the diff shows: its pull
// request or branch; for the work tree or @, the checked-out branch's.
func (a *App) stackAt(st []stackEntry, g *gitView) int {
	key := g.spec
	if src := g.st.Src; src != nil && src.pr == nil {
		key = src.head
	}
	if key == "" || key == "@" {
		out, _ := git(a.dir, "", "rev-parse", "--abbrev-ref", "HEAD")
		key = strings.TrimSpace(out)
	}
	return slices.IndexFunc(st, func(e stackEntry) bool { return e.spec == key || e.head == key })
}

// stackMove is ]p and [p: the diff of the next branch up the stack, or the
// one below.
func (a *App) stackMove(d int) {
	if a.cur.Buf.Kind != KindGit {
		a.notify("not in :diff", a.th.Fg3)
		return
	}
	g := a.cur.Buf.git
	st := a.theStack()
	if len(st) == 0 {
		a.notify("no stack: no open pull request or branch", a.th.Fg3)
		return
	}
	i := a.stackAt(st, g)
	switch {
	case i < 0 && d > 0:
		i = 0
	case i < 0:
		i = len(st) - 1
	default:
		i += d
	}
	if i < 0 || i >= len(st) {
		a.notify("the end of the stack", a.th.Fg3)
		return
	}
	a.openGitDiff(st[i].spec)
}

// pickStack is :stack: the picker over the work tree and the stack, its
// top first.
func (a *App) pickStack() {
	st := a.theStack()
	items := []pickItem{{glyph: Span{"·", a.th.Fg3}, label: "work tree", run: func() { a.openGitDiff("") }}}
	for i := len(st) - 1; i >= 0; i-- {
		e := st[i]
		detail := e.head + " ← " + e.base
		if ci, _ := e.pr.ci(); ci != "" {
			detail += " · " + ci
		}
		if r := e.pr.review(); r != "" {
			detail += " · " + r
		}
		items = append(items, pickItem{glyph: Span{"─", a.th.Fg3}, label: e.label, detail: detail, run: func() { a.openGitDiff(e.spec) }})
	}
	a.openPicker("stack", func(q string) []pickItem { return fuzzy(items, q) })
}

// prURL is the pull request the diff in the window shows, for gx.
func (a *App) prURL() string {
	if b := a.cur.Buf; b.Kind == KindGit {
		if src := b.git.st.Src; src != nil && src.pr != nil {
			return src.pr.URL
		}
	}
	return ""
}

// diffArgsComplete are what :diff <Tab> offers.
func (a *App) diffArgsComplete() []string {
	pool := []string{"turn", "@"}
	for _, e := range a.stack {
		if strings.HasPrefix(e.spec, "#") {
			pool = append(pool, e.spec)
		}
	}
	if out, err := exec.Command("git", "-C", a.dir, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/tags").Output(); err == nil {
		pool = append(pool, strings.Fields(string(out))...)
	}
	return pool
}
