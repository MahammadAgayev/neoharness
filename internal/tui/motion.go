package tui

import (
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// along moves the cursor in its row by a motion.
func (a *App) along(m string, n int) {
	w := a.cur
	l := a.line(w)
	rs := []rune(strings.Repeat(" ", l.PrefixWidth()) + l.Text())
	if j, _, ok := buffers.Dest(rs, styled.RuneAt(rs, w.Col), m, max(n, 1)); ok {
		w.Col = styled.Width(string(rs[:min(j, len(rs))]))
		a.clampCol(w)
	}
}

// find runs f F t or T, after an operator if one came first.
func (a *App) find(f string, r rune, n int) {
	a.keys.lastFind = f[len(f)-1:] + string(r)
	if len(f) > 1 {
		a.editNormal(f[:1]+a.keys.lastFind, n)
		return
	}
	a.along(a.keys.lastFind, n)
}

func (a *App) findAgain(reverse bool, n int) {
	if a.keys.lastFind == "" {
		return
	}
	kind := a.keys.lastFind[:1]
	if reverse {
		kind = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[kind]
	}
	a.along(kind+a.keys.lastFind[1:]+";", n)
}

// motionBinds are the keys that move the cursor in its row.
func (a *App) motionBinds(binds map[string]func(int)) {
	for k, m := range map[string]string{"h": "h", "<Left>": "h", "l": "l", "<Right>": "l", "0": "0", "$": "$", "w": "w", "b": "b", "e": "e", "%": "%"} {
		binds[k] = func(n int) { a.along(m, n) }
	}
	for _, f := range []string{"f", "F", "t", "T"} {
		binds[f] = func(n int) { a.keys.waiting = func(r rune) { a.find(f, r, n) } }
	}
}

// operatorBinds are the keys that change text: each operator with each
// motion and text object, and the short forms of some of them.
func (a *App) operatorBinds(binds map[string]func(int)) {
	motions := []string{"w", "e", "b", "$", "0", "^", "%", "iw", "aw", "ip", "ap", "j", "k", "G", "gg"}
	for obj := range buffers.TextObjects {
		motions = append(motions, "i"+string(obj), "a"+string(obj))
	}
	for _, op := range []string{"d", "c", "y"} {
		for _, f := range []string{"f", "F", "t", "T"} {
			binds[op+f] = func(n int) { a.keys.waiting = func(r rune) { a.find(op+f, r, n) } }
		}
		for _, m := range append(slices.Clone(motions), op) {
			binds[op+m] = func(n int) { a.editNormal(op+m, n) }
		}
	}
	for _, k := range []string{"x", "D", "p", "P", "u", "<C-r>", "J", "s", "S", "C"} {
		binds[k] = func(n int) { a.editNormal(k, n) }
	}
}

// operate runs operator op on s, and reports whether it goes on in Insert.
func (a *App) operate(e *buffers.Editor, op byte, s buffers.Stretch) bool {
	if op != 'y' {
		e.SaveUndo()
	}
	from, to := s.From, s.To
	if s.Lines {
		from.Off, to.Off = 0, len(e.Src[to.Line])
	}
	if from == to && !s.Lines {
		e.Line, e.Off = from.Line, from.Off
		return op == 'c'
	}
	text := e.Between(from, to)
	n := to.Line - from.Line + 1
	if op == 'y' && e.Screen != nil {
		text, n = screenText(e, from, to, s.Lines)
	}
	*e.Reg = buffers.Register{Text: text, Lines: s.Lines}
	switch {
	case op == 'y':
		if e.Line = from.Line; !s.Lines {
			e.Off = from.Off
		}
		a.clip(e.Reg.Text, n)
	case op == 'd' && s.Lines:
		e.CutLines(from.Line, to.Line)
	default:
		e.Remove(from, to)
	}
	return op == 'c'
}

// screenText is the text of the rows from a up to b, and how many lines it
// has: rows that only the width broke are one line again.
func screenText(e *buffers.Editor, a, b buffers.Pos, lines bool) (string, int) {
	var out []string
	for i := a.Line; i <= b.Line; i++ {
		row, l := e.Src[i], e.Screen[i]
		if i == b.Line {
			row = row[:b.Off]
		}
		if i == a.Line {
			row = row[a.Off:]
		}
		switch {
		case l.Wrapped && i > a.Line:
			out[len(out)-1] += l.Gap + string(row)
		case !l.Wrapped && (lines || i > a.Line):
			out = append(out, strings.Repeat(" ", l.Indent)+string(row))
		default:
			out = append(out, string(row))
		}
	}
	if lines {
		for i := range out {
			out[i] = strings.TrimRight(out[i], " ")
		}
	}
	return strings.Join(out, "\n"), len(out)
}

var shortOps = map[string]string{"x": "dl", "s": "cl", "D": "d$", "C": "c$", "S": "cc"}

// editOp runs a Normal mode change on e's cursor line, n times.
func (a *App) editOp(e *buffers.Editor, k string, n int) (insert, ok bool) {
	n = max(n, 1)
	history := func(done bool, end string) {
		a.keys.noRepeat = true
		if !done {
			a.notify("already at "+end+" change", a.th.Fg3)
		}
	}
	if long, ok := shortOps[k]; ok {
		k = long
	}
	switch k {
	case "p", "P":
		e.SaveUndo()
		for range n {
			e.Put(k == "p")
		}
	case "J":
		e.SaveUndo()
		for range max(n-1, 1) {
			e.Join()
		}
	case "u":
		history(e.UndoChange(), "oldest")
	case "<C-r>":
		history(e.RedoChange(), "newest")
	default:
		s, ok := e.Target(k[0], k[1:], n)
		if !ok {
			return false, false
		}
		return a.operate(e, k[0], s), true
	}
	return false, true
}

// visualOp runs k on the selection from p1 to p2.
func (a *App) visualOp(e *buffers.Editor, p1, p2 buffers.Pos, vmode rune, k string) bool {
	if p2.Before(p1) {
		p1, p2 = p2, p1
	}
	if k == "x" {
		k = "d"
	}
	if vmode == vBlock {
		return a.blockOp(e, p1.Line, p2.Line, min(p1.Off, p2.Off), max(p1.Off, p2.Off)+1, k)
	}
	if vmode == 'V' {
		e.Off = 0
		return a.operate(e, k[0], buffers.Stretch{From: p1, To: p2, Lines: true})
	}
	if p2.Off++; p2.Off > len(e.Src[p2.Line]) {
		if p2.Off--; p2.Line+1 < len(e.Src) {
			p2 = buffers.Pos{Line: p2.Line + 1, Off: 0}
		}
	}
	return a.operate(e, k[0], buffers.Stretch{From: p1, To: p2, Lines: false})
}

// rowText is the rows of w as text, for the motions and yanks of a buffer
// with no text of its own.
func (a *App) rowText(w *Window) *buffers.Editor {
	e := &buffers.Editor{Reg: &a.reg, Screen: a.rows(w).all()}
	for _, l := range e.Screen {
		e.Src = append(e.Src, []rune(l.Text()))
	}
	if len(e.Src) == 0 {
		e.Src, e.Screen = [][]rune{nil}, []styled.Line{{}}
	}
	p := a.cellPos(w, w.Cur, w.Col)
	e.Line, e.Off = p.Line, p.Off
	return e
}

// cellPos is the rune of w's row at a column.
func (a *App) cellPos(w *Window, row, col int) buffers.Pos {
	rows := a.rows(w)
	if row < 0 || row >= rows.len() {
		return buffers.Pos{}
	}
	return buffers.Pos{Line: row, Off: styled.RuneAt([]rune(rows.at(row).Text()), max(col-rows.at(row).PrefixWidth(), 0))}
}

// selectObject grows the selection to a text object of the cursor's row.
func (a *App) selectObject(ia string, r rune) {
	w := a.cur
	e := a.rowText(w)
	if r == 'p' {
		s, _ := e.Target('v', ia+"p", 1)
		w.vLine, w.Cur, w.vmode = s.From.Line, s.To.Line, 'V'
		return
	}
	row := &buffers.Editor{Src: e.Src[e.Line : e.Line+1], Off: e.Off}
	s, ok := row.Target('v', ia+string(r), 1)
	if !ok || s.From == s.To || !strings.ContainsRune("w", r) && r > 127 {
		return
	}
	pre, l := a.line(w).PrefixWidth(), row.Src[0]
	w.vLine, w.vCol = w.Cur, pre+styled.Width(string(l[:s.From.Off]))
	w.Col = pre + styled.Width(string(l[:s.To.Off])) - 1
	w.vmode = 'v'
}

// yankVisual yanks the selection of any buffer. A transcript or a document
// has no text of its own, so it yanks from its rows.
func (a *App) yankVisual() {
	w := a.cur
	switch {
	case w.inPrompt || a.mode == modeVisual && w.Buf.Edit() != nil:
		a.editVisual("y")
		return
	case a.mode != modeVisual:
		return
	}
	if w.vmode == vBlock {
		a.yankBlock(w)
	} else {
		a.visualOp(a.rowText(w), a.cellPos(w, w.vLine, w.vCol), a.cellPos(w, w.Cur, w.Col), w.vmode, "y")
	}
	w.vmode = 0
	a.mode = modeNormal
}

// yankBlock yanks the columns of a block in rows. It cuts by column, not by
// rune, so a wide character counts for two, and stays out when it sticks
// out of the block.
func (a *App) yankBlock(w *Window) {
	rows := a.rows(w).all()
	l1, l2 := min(w.vLine, w.Cur), max(w.vLine, w.Cur)
	c1, c2 := min(w.vCol, w.Col), max(w.vCol, w.Col)
	var parts []string
	for i := l1; i <= l2 && i < len(rows); i++ {
		pre := rows[i].PrefixWidth()
		parts = append(parts, cellSlice(rows[i].Text(), max(c1-pre, 0), max(c2-pre+1, 0)))
	}
	a.reg = buffers.Register{Text: strings.Join(parts, "\n")}
	a.clip(a.reg.Text, l2-l1+1)
}

// cellSlice is the runes of s that lie in cells from up to to.
func cellSlice(s string, from, to int) string {
	var b strings.Builder
	c := 0
	for _, r := range s {
		rw := styled.Width(string(r))
		if c >= from && c+rw <= to {
			b.WriteRune(r)
		}
		c += rw
	}
	return b.String()
}

func (a *App) yank() {
	if a.mode == modeVisual {
		a.yankVisual()
		return
	}
	a.editNormal("yy", 1)
}
