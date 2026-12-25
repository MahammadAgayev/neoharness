package tui

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// gitSelection is the hunk lines a Visual selection covers in hunk r, and ends
// Visual. Outside Visual it is nil: the action takes the whole row.
func (a *App) gitSelection(g *gitView, r gitRow) map[int]bool {
	w := a.cur
	if a.mode != modeVisual {
		return nil
	}
	from, to := min(w.vLine, w.Cur), max(w.vLine, w.Cur)
	a.mode, w.vmode = modeNormal, 0
	if r.hunk < 0 {
		return nil
	}
	sel := map[int]bool{}
	for i := from; i <= to && i < len(g.rows); i++ {
		if x := g.rows[i]; x.sec == r.sec && x.file == r.file && x.hunk == r.hunk && x.line >= 0 {
			sel[x.line] = true
		}
	}
	if len(sel) == 0 {
		return nil
	}
	return sel
}

// readOnly says, and tells, that the diff is of commits, which s u X and
// cc do not change.
func (a *App) readOnly(g *gitView) bool {
	if g.st.Src == nil {
		return false
	}
	if a.mode == modeVisual {
		a.mode, a.cur.vmode = modeNormal, 0
	}
	a.notify("read-only: a range · :diff shows the work tree", a.th.Fg3)
	return true
}

// stageOp is what s, u and X do: stage, unstage or discard the row under
// the cursor (a section, a file, a hunk or the selected lines).
type stageOp int

const (
	opStage stageOp = iota
	opUnstage
	opDiscard
)

// gitStage stages, unstages or discards the change under the cursor.
func (a *App) gitStage(op stageOp) {
	g, r, ok := a.gitHere()
	if !ok || a.readOnly(g) {
		return
	}
	sel := a.gitSelection(g, r)
	saved, err := a.stageRow(g, r, sel, op)
	a.refreshGit(false)
	switch {
	case err != nil:
		a.notify(err.Error(), a.th.Alert)
	case saved != "":
		a.notify("discarded · git apply "+saved+" brings it back", a.th.Fg)
	}
}

// gitToggle is fugitive's -: stage what is not staged, unstage what is.
func (a *App) gitToggle() {
	g, r, ok := a.gitHere()
	if !ok || a.readOnly(g) {
		return
	}
	if r.sec == secStaged {
		a.gitStage(opUnstage)
	} else {
		a.gitStage(opStage)
	}
}

// stageRow runs op on row r. A discard returns where it kept what it dropped.
func (a *App) stageRow(g *gitView, r gitRow, sel map[int]bool, op stageOp) (string, error) {
	dir := a.dir
	switch {
	case op == opStage && r.sec == secStaged, op == opUnstage && r.sec != secStaged:
		return "", nil
	case op == opDiscard && r.sec == secStaged:
		return "", fmt.Errorf("u unstages it first; X discards only what is not staged")
	case op == opDiscard && r.sec == secUntracked:
		return "", fmt.Errorf("X keeps new files; delete one yourself")
	}
	var paths []string
	if r.file < 0 {
		for _, f := range g.section(r.sec) {
			paths = append(paths, f.Path)
		}
	} else {
		f := g.file(r)
		if f == nil {
			return "", nil
		}
		if r.hunk >= 0 && r.sec != secUntracked && !f.Binary && !f.isConflict() {
			keep := func(int) bool { return true }
			if sel != nil {
				keep = func(i int) bool { return sel[i] }
			}
			// Unstage and discard apply in reverse, to what the diff's new
			// side is: the lines left out must stay as that side has them.
			patch := f.patch(r.hunk, keep, op != opStage)
			if patch == "" {
				return "", nil
			}
			if op != opDiscard {
				return "", gitApply(dir, patch, true, op == opUnstage)
			}
			saved, err := keepDiscarded(dir, patch, a.now())
			if err != nil {
				return "", err
			}
			if err := gitApply(dir, patch, false, true); err != nil {
				os.Remove(saved)
				return "", err
			}
			return saved, nil
		}
		paths = []string{f.Path}
	}
	if len(paths) == 0 {
		return "", nil
	}
	switch op {
	case opStage:
		_, err := git(dir, "", append([]string{"add", "-A", "--"}, paths...)...)
		return "", err
	case opUnstage:
		if _, err := git(dir, "", append([]string{"reset", "-q", "--"}, paths...)...); err != nil {
			// No commit yet: there is no HEAD to reset to.
			_, err = git(dir, "", append([]string{"rm", "--cached", "-q", "-r", "--"}, paths...)...)
			return "", err
		}
		return "", nil
	}
	// --binary, so a binary file's change can come back too.
	patch, err := git(dir, "", append(append(diffArgs, "--binary", "--"), paths...)...)
	if err != nil {
		return "", err
	}
	saved, err := keepDiscarded(dir, patch, a.now())
	if err != nil {
		return "", err
	}
	if _, err = git(dir, "", append([]string{"checkout", "-q", "--"}, paths...)...); err != nil {
		os.Remove(saved)
		return "", err
	}
	return saved, nil
}

// keepDiscarded saves what X drops, before it goes.
func keepDiscarded(dir, patch string, now time.Time) (string, error) {
	p, err := saveDiscarded(dir, patch, now.Format("20060102-150405.000"))
	if err != nil {
		return "", fmt.Errorf("discard: could not keep a copy: %v", err)
	}
	return p, nil
}

// gitTell is ga: the hunk or the selected lines go into a session's prompt,
// with the file and line, and Insert starts there for what to do with them.
func (a *App) gitTell() {
	g, r, ok := a.gitHere()
	if !ok {
		return
	}
	f := g.file(r)
	if f == nil || r.hunk < 0 {
		a.gitSelection(g, r)
		a.notify("ga works on a hunk or on lines of one", a.th.Fg3)
		return
	}
	sel := a.gitSelection(g, r)
	h := f.Hunks[r.hunk]
	var body []string
	line := 0
	for i, l := range h.Lines {
		if sel != nil && !sel[i] {
			continue
		}
		if line == 0 {
			line = a.rowSrc(r.sec, r.file, r.hunk, i)
		}
		body = append(body, l)
	}
	if len(body) == 0 {
		return
	}
	thread := g.thread
	if thread == "" || !a.knownThread(thread) {
		thread = "coordinator"
	}
	snippet := fmt.Sprintf("%s:%d\n```diff\n%s\n```\n", f.Path, line, strings.Join(body, "\n"))
	a.showThread(thread)
	p := a.cur.Buf.Prompt
	if p == nil {
		return
	}
	if len(p.Text) > 0 && p.Text[len(p.Text)-1] != '\n' {
		p.Text = append(p.Text, '\n')
	}
	p.Text = append(p.Text, []rune(snippet)...)
	p.Cur = len(p.Text)
	a.leavePrompt(a.cur)
	a.insert('a')
}

// rowSrc is the line in the new text of hunk line i.
func (a *App) rowSrc(sec, file, hunk, i int) int {
	b := a.bufs[gitDiffName]
	for k, r := range b.git.rows {
		if r.sec == sec && r.file == file && r.hunk == hunk && r.line == i {
			if ls := b.blocks[0].raw; k < len(ls) {
				return ls[k].Src
			}
		}
	}
	return 1
}

// gitCommit is cc and ca: git commit in the terminal, with the message in
// the person's editor, as fugitive does.
func (a *App) gitCommit(amend bool) {
	if b := a.cur.Buf; b.Kind == KindGit && a.readOnly(b.git) {
		return
	}
	args := []string{"git", "commit"}
	if amend {
		args = append(args, "--amend")
	}
	a.aside(args...)
	a.refreshGit(false)
}
