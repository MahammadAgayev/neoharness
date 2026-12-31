package app

import (
	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
)

import ()

const stageName = "neoharness://stage"

// openStage is :stage: the work tree as git sees it, to stage from.
func (a *App) openStage() {
	b, ok := a.bufs[stageName]
	if !ok {
		b = buffers.New(stageName, buffers.KindGit, &buffers.Stage{Open: map[string]bool{}})
		a.bufs[stageName] = b
	}
	anchor := a.ed.Cur.Buf == b
	if !anchor {
		a.ed.ShowBuf(a.ed.Cur, b)
		a.ed.Cur.Follow = false
	}
	a.refreshGit(anchor)
	// On the first file, so the first key has something to act on.
	if changes := b.Changes(); !ok && len(changes) > 0 {
		a.ed.Cur.Cur = changes[0]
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
	st, err := buffers.ReadStatus(a.dir)
	a.setGitStatus(b, st, err, anchor)
}

func (a *App) setGitStatus(b *buffers.Buffer, st buffers.GitStatus, err error, anchor bool) {
	g := b.Stage()
	type place struct {
		w        *editor.Window
		row      buffers.GitRow
		path     string
		fromFile int
	}
	var places []place
	for _, w := range a.ed.Root.Windows() {
		if w.Buf != b || w.Cur >= len(g.Rows) {
			continue
		}
		p := place{w: w, row: g.Rows[w.Cur]}
		if f := g.File(p.row); f != nil {
			p.path = f.Path
			p.fromFile = w.Cur - g.FileRow(p.row.Sec, p.row.File)
		}
		places = append(places, p)
	}
	g.St, g.Err = st, ""
	if err != nil {
		g.St, g.Err = buffers.GitStatus{}, err.Error()
	}
	g.Draw(a.th)
	for _, p := range places {
		to := p.w.Cur
		if anchor && p.path != "" {
			if fi := g.Find(p.row.Sec, p.path); fi >= 0 {
				to = g.FileRow(p.row.Sec, fi)
				for n := 0; n < p.fromFile && to+1 < len(g.Rows); n++ {
					if r := g.Rows[to+1]; r.Sec != p.row.Sec || r.File != fi {
						break
					}
					to++
				}
			}
		}
		to = max(min(to, len(g.Rows)-1), 0)
		// A Visual selection moves with the lines it covers.
		if p.w.Vmode != 0 {
			p.w.VLine = max(min(p.w.VLine+to-p.w.Cur, len(g.Rows)-1), 0)
		}
		p.w.Top = max(p.w.Top+to-p.w.Cur, 0)
		p.w.Cur = to
		a.ed.ClampCol(p.w)
	}
}

// gitHere is the diff buffer and the row under the cursor, or a notice.
func (a *App) gitHere() (*buffers.Stage, buffers.GitRow, bool) {
	b := a.ed.Cur.Buf
	if b.Stage() == nil {
		a.notify("not in :stage", a.th.Fg3)
		return nil, buffers.GitRow{}, false
	}
	g := b.Stage()
	if a.ed.Cur.Cur >= len(g.Rows) || g.Rows[a.ed.Cur.Cur].Sec < 0 {
		a.notify("no file here", a.th.Fg3)
		return nil, buffers.GitRow{}, false
	}
	return g, g.Rows[a.ed.Cur.Cur], true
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
	fs, at := g.Section(r.Sec), g.FileRow(r.Sec, r.File)
	if r.File >= 0 {
		fs = fs[r.File : r.File+1]
	} else {
		at = a.ed.Cur.Cur
	}
	show := op == foldOpen
	if op == foldToggle {
		show = false
		for _, f := range fs {
			show = show || !g.Open[buffers.FoldKey(r.Sec, f.Path)]
		}
	}
	for _, f := range fs {
		k := buffers.FoldKey(r.Sec, f.Path)
		if show {
			g.Open[k] = true
		} else {
			delete(g.Open, k)
		}
	}
	g.Draw(a.th)
	a.ed.Cur.Cur = at
	a.ed.ClampCol(a.ed.Cur)
}
