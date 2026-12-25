package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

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
