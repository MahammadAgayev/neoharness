package app

import (
	"os/exec"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

const reviewName = "neoharness://review"

// openReview is :diff [base]: it reads git and shows the chunk you were at.
func (a *App) openReview(base string) {
	b, ok := a.bufs[reviewName]
	if !ok {
		b = buffers.New(reviewName, buffers.KindReview, &buffers.Review{})
		a.bufs[reviewName] = b
	}
	next := &buffers.Review{Base: base, Session: b.Review().Session}
	if a.ed.Cur.Buf.Kind == buffers.KindChat {
		next.Session = a.ed.Cur.Buf.Session
	}
	if err := next.Read(a.dir); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	same := false
	if base == b.Review().Base {
		same = next.GoTo(b.Review())
	}
	b.Content = next
	if a.ed.Cur.Buf != b {
		a.ed.ShowBuf(a.ed.Cur, b)
	}
	a.renderReview(b, same)
}

// renderReview draws the chunk. The windows on it go to its first change,
// unless keep says it is the chunk they already show.
func (a *App) renderReview(b *buffers.Buffer, keep bool) {
	v := b.Review()
	first := v.Draw(a.th)
	if len(v.Chunks) == 0 {
		return
	}
	for _, w := range a.ed.Root.Windows() {
		if w.Buf != b {
			continue
		}
		w.Follow = false
		if !keep {
			w.Top, w.Cur, w.Col = 0, v.RowOf(first, a.ed.TextWidth(w)), 0
		}
		w.Cur = min(w.Cur, a.ed.LineCount(w)-1)
		a.ed.ClampCol(w)
	}
}

// reviewMove is ]c and [c in :diff: the next or the previous chunk.
func (a *App) reviewMove(d int) {
	b := a.ed.Cur.Buf
	v := b.Review()
	to := max(min(v.At+d, len(v.Chunks)-1), 0)
	if to == v.At || len(v.Chunks) == 0 {
		where := "the last chunk"
		if d < 0 {
			where = "the first chunk"
		}
		if len(v.Chunks) == 0 {
			where = "nothing to review"
		}
		a.notify(where, a.th.Fg3)
		return
	}
	v.At = to
	a.renderReview(b, false)
}

// askAboutChunk is ga in :diff: the place of the chunk, or of the Visual
// lines, goes into the prompt of the session, and you write what to change.
func (a *App) askAboutChunk() {
	w := a.ed.Cur
	if w.Buf.Kind != buffers.KindReview || len(w.Buf.Review().Chunks) == 0 {
		a.notify("no chunk here", a.th.Fg3)
		return
	}
	v := w.Buf.Review()
	ref := v.Ref(v.At)
	if a.ed.Mode == editor.ModeVisual {
		ls := a.ed.Rows(w).Text
		from, to := ls[min(w.VLine, w.Cur)], ls[max(w.VLine, w.Cur)]
		if from.Src > 0 {
			ref = buffers.LineRef(from.Item, from.Src, to.Src)
		}
		a.ed.Mode, w.Vmode = editor.ModeNormal, 0
	}
	to := v.Session
	if s, ok := a.srv.sessions[to]; !ok || s.State == protocol.StateResolved {
		to = a.srv.lastSession()
	}
	if s, ok := a.srv.sessions[to]; !ok || s.State == protocol.StateResolved {
		a.notify("no open session", a.th.Alert)
		return
	}
	a.showSession(to)
	p := a.ed.Cur.Buf.Prompt()
	p.SaveUndo()
	p.ToEnd()
	if t := p.Text(); t != "" && !strings.HasSuffix(t, "\n") {
		p.InsertText("\n")
	}
	p.InsertText(ref + " ")
	a.ed.ToInsert(a.ed.Cur)
	a.fetchCompletions(a.ed.Cur.Buf, "")
}

// openChunkFile is <CR> and gf in :diff: the file at the line, in your editor.
func (a *App) openChunkFile(l styled.Line) {
	if l.Item == "" {
		a.notify("no file on this line", a.th.Fg3)
		return
	}
	a.editAt(l.Item, max(l.Src, 1))
	a.openReview(a.ed.Cur.Buf.Review().Base)
}

// diffBases are what :diff <Tab> offers.
func (a *App) diffBases() []string {
	out, err := exec.Command("git", "-C", a.dir, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/remotes", "refs/tags").Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}
