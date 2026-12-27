package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// diffNote is a review note: lines of a diff, where they are, and what the
// person said about them.
type diffNote struct {
	where     string
	path      string
	line, row int
	body      []string
	text      string
}

// noteAt is the hunk under the cursor, or the lines a Visual selection
// covers in it, as a note without text.
func (a *App) noteAt() (*diffNote, bool) {
	g, r, ok := a.gitHere()
	if !ok {
		return nil, false
	}
	sel := a.gitSelection(g, r)
	f := g.file(r)
	if f == nil || r.hunk < 0 {
		a.notify("a note takes a hunk or lines of one", a.th.Fg3)
		return nil, false
	}
	n := &diffNote{where: "the work tree", path: f.Path, row: a.cur.Cur}
	if src := g.st.Src; src != nil {
		n.where = src.label
	}
	for i, l := range f.Hunks[r.hunk].Lines {
		if sel != nil && !sel[i] {
			continue
		}
		if n.line == 0 {
			n.line = a.rowSrc(r.sec, r.file, r.hunk, i)
		}
		n.body = append(n.body, l)
	}
	return n, len(n.body) > 0
}

// gitNote is ga: it takes the hunk or the selected lines and opens :note
// for what to say about them.
func (a *App) gitNote() {
	n, ok := a.noteAt()
	if !ok {
		return
	}
	a.bufs[gitDiffName].git.draft = n
	a.startCmd(':')
	a.cmd.text = []rune("note ")
	a.cmd.cur = len(a.cmd.text)
}

// addNote is :note [text]: the lines ga took, or the hunk under the cursor,
// join the notes with text.
func (a *App) addNote(text string) {
	b := a.bufs[gitDiffName]
	if b == nil || a.cur.Buf != b {
		a.notify(":note works in :diff, on a hunk", a.th.Fg3)
		return
	}
	g := b.git
	n := g.draft
	g.draft = nil
	if n == nil || n.row != a.cur.Cur || !g.draftFits(n, a.cur.Cur) {
		var ok bool
		if n, ok = a.noteAt(); !ok {
			return
		}
	}
	n.text = text
	g.notes = append(g.notes, *n)
	a.renderGit(b)
	a.notify(fmt.Sprintf("%d %s · :send gives them to %s", len(g.notes), plural(len(g.notes), "note"), a.sendTo(g, "")), a.th.Fg)
}

// draftFits says the draft ga made is of the file and diff under row, so a
// :note after another diff or a refresh does not take it.
func (g *gitView) draftFits(n *diffNote, row int) bool {
	if row >= len(g.rows) {
		return false
	}
	f := g.file(g.rows[row])
	where := "the work tree"
	if g.st.Src != nil {
		where = g.st.Src.label
	}
	return f != nil && f.Path == n.path && n.where == where
}

// sendTo is the session :send writes to: the one named, else the one :diff
// was opened from, else the one that
// moved last.
func (a *App) sendTo(g *gitView, name string) string {
	switch {
	case name != "":
		return name
	case g.session != "":
		if _, ok := a.sessions[g.session]; ok {
			return g.session
		}
	}
	return a.lastSession()
}

// notesText is the notes as one message.
func notesText(ns []diffNote) string {
	var b strings.Builder
	where := ""
	for i, n := range ns {
		if n.where != where {
			where = n.where
			if i > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "Review notes on %s:\n", where)
		}
		fmt.Fprintf(&b, "\n%d. %s:%d\n", i+1, n.path, n.line)
		if n.text != "" {
			b.WriteString(n.text + "\n")
		}
		b.WriteString("```diff\n" + strings.Join(n.body, "\n") + "\n```\n")
	}
	return b.String()
}

// sendNotes is :send [session]: every note goes to a session as one
// message, so it fixes them in one turn.
func (a *App) sendNotes(name string) {
	b := a.bufs[gitDiffName]
	if b == nil || len(b.git.notes) == 0 {
		a.notify("no notes · ga on a hunk in :diff makes one", a.th.Fg3)
		return
	}
	g := b.git
	to := a.sendTo(g, name)
	if !a.knownSession(to) {
		a.notify("no session "+to, a.th.Alert)
		return
	}
	if err := a.c.Send(a.workspace, to, notesText(g.notes)); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	n := len(g.notes)
	g.notes = nil
	a.renderGit(b)
	a.notify(fmt.Sprintf("sent %d %s to %s", n, plural(n, "note"), to), a.th.Fg)
}

// showNotes is :notes, the notes as :send will send them; :notes! drops
// them.
func (a *App) showNotes(drop bool) {
	b := a.bufs[gitDiffName]
	if b == nil || len(b.git.notes) == 0 {
		a.notify("no notes", a.th.Fg3)
		return
	}
	if drop {
		n := len(b.git.notes)
		b.git.notes = nil
		a.renderGit(b)
		a.notify(fmt.Sprintf("dropped %d %s", n, plural(n, "note")), a.th.Fg)
		return
	}
	nb := a.readOnlyBuf("neoharness://notes", "notes", strings.Split(strings.TrimRight(notesText(b.git.notes), "\n"), "\n"), 0)
	a.showBuf(a.cur, nb)
	a.cur.Follow = false
}

// readOnlyBuf fills a read-only buffer with lines, numbered from first
// when first > 0.
func (a *App) readOnlyBuf(name, title string, text []string, first int) *Buffer {
	b, ok := a.bufs[name]
	if !ok {
		b = newBuffer(name, KindTool)
		a.bufs[name] = b
	}
	b.Title, b.changes = title, nil
	gut := len(strconv.Itoa(first + len(text)))
	lines := make([]Line, len(text))
	for i, s := range text {
		pre := []Span{{" ", a.th.Fg}}
		if first > 0 {
			pre = append(pre, Span{fmt.Sprintf("%*d ", gut, first+i), a.th.Fg3})
		}
		lines[i] = Line{Prefix: pre, Spans: []Span{{untab(s), a.th.Fg2}}}
	}
	b.SetLines(lines)
	return b
}

// openInDiff is <CR> and gf in :diff: the file at the line, in the editor
// when the diff's head is the checkout, else read-only at the head.
func (a *App) openInDiff(l Line) {
	if l.Item == "" {
		return
	}
	g := a.cur.Buf.git
	src := g.st.Src
	if src == nil {
		a.editAt(l.Item, max(l.Src, 1))
		a.refreshGit(true)
		return
	}
	// The editor shows the file on disk: right only when it is the head's.
	if head, ok := revParse(a.dir, "HEAD"); ok && head == src.headRev {
		if out, err := git(a.dir, "", "status", "--porcelain", "--", l.Item); err == nil && out == "" {
			if _, err := os.Stat(filepath.Join(a.dir, l.Item)); err == nil {
				a.editAt(l.Item, max(l.Src, 1))
				return
			}
		}
	}
	out, err := git(a.dir, "", "show", src.headRev+":"+l.Item)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b := a.readOnlyBuf("neoharness://show/"+src.headRev+":"+l.Item, l.Item+" @ "+short(src.headRev), strings.Split(strings.TrimSuffix(out, "\n"), "\n"), 1)
	a.showBuf(a.cur, b)
	a.cur.Follow = false
	a.cur.Cur = max(l.Src-1, 0)
	center(a.cur)
}
