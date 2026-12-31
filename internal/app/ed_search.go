package app

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// searchDir is the way n goes: down after /, up after ?.
func (a *Editor) searchDir() int {
	if a.searchBack {
		return -1
	}
	return 1
}

// seek moves the cursor to the next match of q, and with report says which
// match it is, or that there is none.
func (a *Editor) seek(q string, d int, report bool) bool {
	w := a.cur
	re := styled.VimPattern(q, strings.ToLower(q) == q)
	if e := w.Buf.Edit(); e != nil {
		a.fromWindow(w)
		p, ok := e.Find(re, d)
		if !ok {
			if report {
				a.host.Notify("pattern not found: "+q, a.th.Alert)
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
			a.searchCount(re, rows, p.Line, len(string(e.Src[p.Line][:p.Off])), wrapped)
		}
		e.Line, e.Off, e.Shown, e.ShownTo = p.Line, p.Off, p.Line, p.Line
		a.toWindow(w)
		return true
	}
	lines := w.displayLines(a.textWidth(w), a.th, a.spin).all()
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
					a.searchCount(re, rows, i, j, d > 0 && i <= w.Cur || d < 0 && i >= w.Cur)
				}
				a.moveTo(w, i)
				w.Col = lines[i].PrefixWidth() + styled.Width(text[:j])
				w.Follow = false
				return true
			}
		}
	}
	if report {
		a.host.Notify("pattern not found: "+q, a.th.Alert)
	}
	return false
}

// searchCount shows the search with which match the cursor is on and how
// many there are, and W when it went past the end, as Neovim does when
// shortmess has no S: "/session  W [1/7]". at is the match's byte in its row.
func (a *Editor) searchCount(re *regexp.Regexp, rows []string, row, at int, wrapped bool) {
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
	if a.searchBack {
		dir = "?"
	}
	if wrapped {
		w = "W "
	}
	a.host.Notify(fmt.Sprintf("%s%s  %s[%d/%d]", dir, a.search, w, n, total), a.th.Fg2)
}
