package editor

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// SearchDir is the way n goes: down after /, up after ?.
func (ed *Editor) SearchDir() int {
	if ed.SearchBack {
		return -1
	}
	return 1
}

// Seek moves the cursor to the next match of q, and with report says which
// match it is, or that there is none.
func (ed *Editor) Seek(q string, d int, report bool) bool {
	w := ed.Cur
	re := styled.VimPattern(q, strings.ToLower(q) == q)
	if e := w.Buf.Edit(); e != nil {
		ed.FromWindow(w)
		p, ok := e.Find(re, d)
		if !ok {
			if report {
				ed.host.Notify("pattern not found: "+q, ed.Th.Alert)
			}
			return false
		}
		wrapped := d > 0 && (p.Line < e.Line || p.Line == e.Line && p.Off <= e.Off) ||
			d < 0 && (p.Line > e.Line || p.Line == e.Line && p.Off >= e.Off)
		rows := make([]string, len(e.Src))
		for i, l := range e.Src {
			rows[i] = string(l)
		}
		if report {
			ed.searchCount(re, rows, p.Line, len(string(e.Src[p.Line][:p.Off])), wrapped)
		}
		e.Line, e.Off, e.Shown, e.ShownTo = p.Line, p.Off, p.Line, p.Line
		ed.ToWindow(w)
		return true
	}
	lines := w.DisplayLines(ed.TextWidth(w), ed.Th, ed.Spin).All()
	for step := 1; step <= len(lines); step++ {
		i := ((w.Cur+d*step)%len(lines) + len(lines)) % len(lines)
		text := lines[i].Text()
		// A match may go on in the next row of a wrapped line. A rendered
		// wrap drops the space at the break, the source keeps it.
		var joins []string
		if i+1 < len(lines) && lines[i+1].Text() != "" {
			next := lines[i+1].Text()
			joins = []string{text + next, text + " " + next}
		}
		for _, s := range append([]string{text}, joins...) {
			if m := re.FindStringIndex(s); m != nil && m[0] < len(text) {
				j := m[0]
				rows := make([]string, len(lines))
				for k, l := range lines {
					rows[k] = l.Text()
				}
				if report {
					ed.searchCount(re, rows, i, j, d > 0 && i <= w.Cur || d < 0 && i >= w.Cur)
				}
				ed.MoveTo(w, i)
				w.Col = lines[i].PrefixWidth() + styled.Width(text[:j])
				w.Follow = false
				return true
			}
		}
	}
	if report {
		ed.host.Notify("pattern not found: "+q, ed.Th.Alert)
	}
	return false
}

// searchCount shows the search with which match the cursor is on and how
// many there are, and W when it went past the end, as Neovim does when
// shortmess has no S: "/session  W [1/7]". at is the match's byte in its row.
func (ed *Editor) searchCount(re *regexp.Regexp, rows []string, row, at int, wrapped bool) {
	n, total := 0, 0
	for i, r := range rows {
		for _, m := range re.FindAllStringIndex(r, -1) {
			total++
			if i < row || i == row && m[0] <= at {
				n++
			}
		}
	}
	// A match over a wrapped row's break is in no single row.
	n, total = max(n, 1), max(total, n, 1)
	dir, w := "/", ""
	if ed.SearchBack {
		dir = "?"
	}
	if wrapped {
		w = "W "
	}
	ed.host.Notify(fmt.Sprintf("%s%s  %s[%d/%d]", dir, ed.Search, w, n, total), ed.Th.Fg2)
}
