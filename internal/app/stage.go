package app

import (
	"fmt"
	"os"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
)

// gitSelection is the hunk lines a Visual selection covers in hunk r, and ends
// Visual. Outside Visual it is nil: the action takes the whole row.
func (a *App) gitSelection(g *buffers.Stage, r buffers.GitRow) map[int]bool {
	w := a.ed.Cur
	if a.ed.Mode != editor.ModeVisual {
		return nil
	}
	from, to := min(w.VLine, w.Cur), max(w.VLine, w.Cur)
	a.ed.Mode, w.Vmode = editor.ModeNormal, 0
	if r.Hunk < 0 {
		return nil
	}
	sel := map[int]bool{}
	for i := from; i <= to && i < len(g.Rows); i++ {
		if x := g.Rows[i]; x.Sec == r.Sec && x.File == r.File && x.Hunk == r.Hunk && x.Line >= 0 {
			sel[x.Line] = true
		}
	}
	if len(sel) == 0 {
		return nil
	}
	return sel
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
	if !ok {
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
	_, r, ok := a.gitHere()
	if !ok {
		return
	}
	if r.Sec == buffers.SecStaged {
		a.gitStage(opUnstage)
	} else {
		a.gitStage(opStage)
	}
}

// stageRow runs op on row r. A discard returns where it kept what it dropped.
func (a *App) stageRow(g *buffers.Stage, r buffers.GitRow, sel map[int]bool, op stageOp) (string, error) {
	dir := a.dir
	switch {
	case op == opStage && r.Sec == buffers.SecStaged, op == opUnstage && r.Sec != buffers.SecStaged:
		return "", nil
	case op == opDiscard && r.Sec == buffers.SecStaged:
		return "", fmt.Errorf("u unstages it first; X discards only what is not staged")
	case op == opDiscard && r.Sec == buffers.SecUntracked:
		return "", fmt.Errorf("X keeps new files; delete one yourself")
	}
	var paths []string
	if r.File < 0 {
		for _, f := range g.Section(r.Sec) {
			paths = append(paths, f.Path)
		}
	} else {
		f := g.File(r)
		if f == nil {
			return "", nil
		}
		if r.Hunk >= 0 && r.Sec != buffers.SecUntracked && !f.Binary && !f.IsConflict() {
			keep := func(int) bool { return true }
			if sel != nil {
				keep = func(i int) bool { return sel[i] }
			}
			// Unstage and discard apply in reverse, to what the diff's new
			// side is: the lines left out must stay as that side has them.
			patch := f.Patch(r.Hunk, keep, op != opStage)
			if patch == "" {
				return "", nil
			}
			if op != opDiscard {
				return "", buffers.GitApply(dir, patch, true, op == opUnstage)
			}
			saved, err := keepDiscarded(dir, patch, a.now())
			if err != nil {
				return "", err
			}
			if err := buffers.GitApply(dir, patch, false, true); err != nil {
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
		_, err := buffers.Git(dir, "", append([]string{"add", "-A", "--"}, paths...)...)
		return "", err
	case opUnstage:
		if _, err := buffers.Git(dir, "", append([]string{"reset", "-q", "--"}, paths...)...); err != nil {
			// No commit yet: there is no HEAD to reset to.
			_, err = buffers.Git(dir, "", append([]string{"rm", "--cached", "-q", "-r", "--"}, paths...)...)
			return "", err
		}
		return "", nil
	}
	// --binary, so a binary file's change can come back too.
	patch, err := buffers.Git(dir, "", append(append(buffers.DiffArgs, "--binary", "--"), paths...)...)
	if err != nil {
		return "", err
	}
	saved, err := keepDiscarded(dir, patch, a.now())
	if err != nil {
		return "", err
	}
	if _, err = buffers.Git(dir, "", append([]string{"checkout", "-q", "--"}, paths...)...); err != nil {
		os.Remove(saved)
		return "", err
	}
	return saved, nil
}

// keepDiscarded saves what X drops, before it goes.
func keepDiscarded(dir, patch string, now time.Time) (string, error) {
	p, err := buffers.SaveDiscarded(dir, patch, now.Format("20060102-150405.000"))
	if err != nil {
		return "", fmt.Errorf("discard: could not keep a copy: %v", err)
	}
	return p, nil
}

// gitCommit is cc and ca: git commit in the terminal, with the message in
// the person's editor, as fugitive does.
func (a *App) gitCommit(amend bool) {
	args := []string{"git", "commit"}
	if amend {
		args = append(args, "--amend")
	}
	a.aside(args...)
	a.refreshGit(false)
}
