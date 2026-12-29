package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// diffComment is a review comment: lines of a diff, where they are, what the
// person said about them, and how far the session it went to is.
type diffComment struct {
	where          string
	path           string
	sec, line, row int
	body           []string
	text           string
	// to is the session it was sent to, and msg the message it was in.
	to, msg string
	state   commentState
}

type commentState int

const (
	commentNew commentState = iota
	commentSent
	// commentRead says a turn of the session began with it.
	commentRead
	commentDone
	commentFailed
)

// srcName is what the diff is of, as a comment names it.
func (g *gitView) srcName() string {
	if g.st.Src != nil {
		return g.st.Src.label
	}
	return "the work tree"
}

// commentAt is the hunk under the cursor, or the lines a Visual selection
// covers in it, as a comment without text.
func (a *App) commentAt() (*diffComment, bool) {
	g, r, ok := a.gitHere()
	if !ok {
		return nil, false
	}
	sel := a.gitSelection(g, r)
	f := g.file(r)
	if f == nil || r.hunk < 0 {
		a.notify("a comment takes a hunk or lines of one", a.th.Fg3)
		return nil, false
	}
	c := &diffComment{where: g.srcName(), path: f.Path, sec: r.sec, row: a.cur.Cur}
	for i, l := range f.Hunks[r.hunk].Lines {
		if sel != nil && !sel[i] {
			continue
		}
		if c.line == 0 {
			c.line = a.rowSrc(r.sec, r.file, r.hunk, i)
		}
		c.body = append(c.body, l)
	}
	return c, len(c.body) > 0
}

// gitComment is ga: it takes the hunk or the selected lines and opens
// :comment for what to say about them.
func (a *App) gitComment() {
	c, ok := a.commentAt()
	if !ok {
		return
	}
	a.bufs[gitDiffName].git.draft = c
	a.startCmd(':')
	a.cmd.text = []rune("comment ")
	a.cmd.cur = len(a.cmd.text)
}

// addComment is :comment [text]: the lines ga took, or the hunk under the
// cursor, join the comments with text.
func (a *App) addComment(text string) {
	b := a.bufs[gitDiffName]
	if b == nil || a.cur.Buf != b {
		a.notify(":comment works in :diff, on a hunk", a.th.Fg3)
		return
	}
	g := b.git
	c := g.draft
	g.draft = nil
	if c == nil || c.row != a.cur.Cur || !g.draftFits(c, a.cur.Cur) {
		var ok bool
		if c, ok = a.commentAt(); !ok {
			return
		}
	}
	c.text = text
	g.comments = append(g.comments, c)
	a.redrawComments(b)
	// The header says it too, but may be off the screen.
	a.notify(g.toSend(), a.th.Fg)
}

// draftFits says the draft ga made is of the file and diff under row, so a
// :comment after another diff or a refresh does not take it.
func (g *gitView) draftFits(c *diffComment, row int) bool {
	if row >= len(g.rows) {
		return false
	}
	f := g.file(g.rows[row])
	return f != nil && f.Path == c.path && c.where == g.srcName()
}

// redrawComments draws the diff again with its comments; the cursor keeps
// its line.
func (a *App) redrawComments(b *Buffer) {
	if g := b.git; g.err == "" && !g.loading {
		a.setGitStatus(b, g.st, nil, true)
	}
}

// commentRows says under which row of the diff each comment shows: the last
// of its lines. Lines that are there twice take the place nearest to where
// they were; a comment whose lines changed shows only in :comments.
func (g *gitView) commentRows() map[gitRow][]int {
	out := map[gitRow][]int{}
	for ci, c := range g.comments {
		if c.where != g.srcName() {
			continue
		}
		best, at := -1, gitRow{}
		for sec := range secNames {
			for fi, f := range g.section(sec) {
				if f.Path != c.path {
					continue
				}
				for hi, h := range f.Hunks {
					for i := 0; i+len(c.body) <= len(h.Lines); i++ {
						if !slices.Equal(h.Lines[i:i+len(c.body)], c.body) {
							continue
						}
						far := max(h.NewStart+i-c.line, c.line-h.NewStart-i)
						if sec != c.sec {
							far += 1 << 30
						}
						if best < 0 || far < best {
							best, at = far, gitRow{sec: sec, file: fi, hunk: hi, line: i + len(c.body) - 1}
						}
					}
				}
			}
		}
		if best >= 0 {
			out[at] = append(out[at], ci)
		}
	}
	return out
}

// commentSpans is a comment as a row: what it says, and where it went.
func (a *App) commentSpans(c *diffComment) []Span {
	th := a.th
	mark, text := th.Fg3, Span{flatten(c.text), th.Fg}
	if c.text == "" {
		text = Span{"no text", th.Fg3}
	}
	state := Span{}
	switch c.state {
	case commentNew:
		mark = th.Wait
	case commentSent, commentRead:
		state = Span{" · sent to " + c.to, th.Fg3}
	case commentDone:
		state = Span{" · " + c.to + " is done", th.Done}
	case commentFailed:
		state = Span{" · " + c.to + " failed", th.Alert}
	}
	return []Span{{"✎ ", mark}, text, state}
}

// unsent are the comments no session has.
func (g *gitView) unsent() []*diffComment {
	return slices.DeleteFunc(slices.Clone(g.comments), func(c *diffComment) bool { return c.state != commentNew })
}

// toSend is how many comments no session has, and how to send them.
func (g *gitView) toSend() string {
	n := len(g.unsent())
	return fmt.Sprintf("%d %s to send · :comments send", n, plural(n, "comment"))
}

// commentsText is comments as one message.
func commentsText(cs []*diffComment) string {
	var b strings.Builder
	where := ""
	for i, c := range cs {
		if c.where != where {
			where = c.where
			if i > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, commentsHead+"%s:\n", where)
		}
		fmt.Fprintf(&b, "\n%d. %s:%d\n", i+1, c.path, c.line)
		if c.text != "" {
			b.WriteString(c.text + "\n")
		}
		b.WriteString("```diff\n" + strings.Join(c.body, "\n") + "\n```\n")
	}
	return b.String()
}

// commentsHead starts a message of comments.
const commentsHead = "Review comments on "

var commentPlace = regexp.MustCompile(`(?m)^\d+\. (\S.*:\d+)$`)

// commentPlaces is the file:line of each comment in a message of
// commentsText, nil for another message.
func commentPlaces(text string) []string {
	if !strings.HasPrefix(text, commentsHead) {
		return nil
	}
	var at []string
	for _, m := range commentPlace.FindAllStringSubmatch(text, -1) {
		at = append(at, m[1])
	}
	return at
}

// reviewLabel is a message of comments in one row, "" for another message.
func reviewLabel(text string) string {
	at := commentPlaces(text)
	if at == nil {
		return ""
	}
	return fmt.Sprintf("%d %s · %s", len(at), plural(len(at), "comment"), strings.Join(at, ", "))
}

// commentsCmd is :comments: the list, ! to drop them, and send [session].
func (a *App) commentsCmd(c exCall) {
	b := a.bufs[gitDiffName]
	switch {
	case b == nil || len(b.git.comments) == 0:
		a.notify("no comments · ga on a hunk in :diff makes one", a.th.Fg3)
	case c.Bang:
		n := len(b.git.comments)
		b.git.comments = nil
		a.redrawComments(b)
		a.notify(fmt.Sprintf("dropped %d %s", n, plural(n, "comment")), a.th.Fg)
	case c.arg(0) == "":
		a.showComments(b.git)
	case c.arg(0) != "send":
		a.notify("usage: :comments, :comments! or :comments send [session]", a.th.Fg3)
	case len(b.git.unsent()) == 0:
		a.notify("every comment is sent · ga on a hunk makes one", a.th.Fg3)
	case c.arg(1) != "":
		a.sendComments(b, c.arg(1))
	default:
		a.pickReceiver(b)
	}
}

// pickReceiver asks which session gets the comments. The one :diff was
// opened from comes first, else the one that moved last; the only session
// gets them at once.
func (a *App) pickReceiver(b *Buffer) {
	g := b.git
	first, why := g.session, "opened this diff"
	if v, ok := a.sessions[first]; !ok || v.State == protocol.StateResolved {
		first, why = a.lastSession(), "moved last"
	}
	items := a.sessionItems()
	for i := range items {
		it := &items[i]
		to := it.label
		it.run, it.split, it.session = func() { a.sendComments(b, to) }, nil, ""
		if to == first {
			it.detail = why + " · " + it.detail
		}
	}
	slices.SortStableFunc(items, func(x, y pickItem) int {
		switch {
		case x.label == first:
			return -1
		case y.label == first:
			return 1
		}
		return 0
	})
	switch n := len(g.unsent()); len(items) {
	case 0:
		a.notify("no open session", a.th.Alert)
	case 1:
		items[0].run()
	default:
		a.openPicker(fmt.Sprintf("send %d %s to", n, plural(n, "comment")), func(q string) []pickItem { return fuzzy(items, q) })
	}
}

// sendComments gives every comment not sent yet to a session as one message,
// so it answers them in one turn. The ones that are done leave.
func (a *App) sendComments(b *Buffer, to string) {
	g := b.git
	if !a.knownSession(to) {
		a.notify("no session "+to, a.th.Alert)
		return
	}
	cs := g.unsent()
	msg := strings.TrimSpace(commentsText(cs))
	if err := a.c.Send(a.workspace, to, msg); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	g.comments = slices.DeleteFunc(g.comments, func(c *diffComment) bool { return c.state == commentDone })
	for _, c := range cs {
		c.to, c.msg, c.state = to, msg, commentSent
	}
	a.redrawComments(b)
	a.notify(fmt.Sprintf("sent %d %s to %s", len(cs), plural(len(cs), "comment"), to), a.th.Fg)
}

// followComments moves the comments a session has with its turn. A session
// that is busy reads them later, so the turn that counts is the one that
// begins with their message.
func (a *App) followComments(session string, e protocol.Event) {
	b := a.bufs[gitDiffName]
	if b == nil || e.Parent != "" {
		return
	}
	changed, done := false, 0
	for _, c := range b.git.comments {
		if c.to != session {
			continue
		}
		was := c.state
		switch {
		case e.Kind == protocol.EventMessage && c.state == commentSent && strings.TrimSpace(e.Text) == c.msg:
			c.state = commentRead
		case e.Kind == protocol.EventTakeBack && c.state != commentDone && strings.TrimSpace(e.Text) == c.msg:
			c.state, c.to = commentNew, ""
		case e.Kind == protocol.EventTurnEnd && c.state == commentRead:
			c.state = commentDone
			done++
		case e.Kind == protocol.EventError && c.state == commentRead:
			c.state = commentFailed
		}
		changed = changed || c.state != was
	}
	if changed {
		a.redrawComments(b)
	}
	// The diff holds still until it is asked, so say how to see the change.
	if done > 0 && slices.ContainsFunc(a.root.windows(), func(w *Window) bool { return w.Buf == b }) {
		a.notify(fmt.Sprintf("%s is done with %d %s · :diff! shows the change", session, done, plural(done, "comment")), a.th.Fg)
	}
}

// showComments is :comments: each comment with its state and its lines, also
// one whose lines are no longer in the diff.
func (a *App) showComments(g *gitView) {
	var lines []Line
	in := []Span{{" ", a.th.Fg}}
	for i, c := range g.comments {
		if i > 0 {
			lines = append(lines, Line{Prefix: in})
		}
		lines = append(lines, Line{Prefix: in, Spans: a.commentSpans(c)},
			Line{Prefix: in, Spans: []Span{{fmt.Sprintf("  %s:%d · %s", c.path, c.line, c.where), a.th.Fg3}}})
		for _, l := range c.body {
			lines = append(lines, Line{Prefix: in, Spans: []Span{{"  " + untab(l), a.th.Fg2}}})
		}
	}
	b := a.readOnlyBuf("neoharness://comments", "comments", nil, 0)
	b.SetLines(lines)
	a.showBuf(a.cur, b)
	a.cur.Follow = false
}

// dropComment is X on a comment: the comment goes, not the code.
func (a *App) dropComment(i int) {
	b := a.cur.Buf
	b.git.comments = slices.Delete(b.git.comments, i, i+1)
	a.redrawComments(b)
	a.notify("dropped the comment", a.th.Fg)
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
