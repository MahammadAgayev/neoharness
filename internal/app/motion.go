package app

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// along moves the cursor by a motion, over the text of a file or a prompt, or
// over the rows of the window.
func (a *Editor) along(m string, n int) {
	w := a.cur
	// 0 ^ $ stay in the row on screen when a long line wraps.
	if e := a.editing(w); e != nil && !strings.Contains("0^$", m) {
		a.fromWindow(w)
		a.goTo(w, e.Move(m, n))
		return
	}
	rows := a.rows(w)
	if rows.len() == 0 {
		return
	}
	// A motion reads one row many times.
	at, row := -1, []rune(nil)
	t := buffers.Text{N: rows.len(), Line: func(i int) []rune {
		if i != at {
			at, row = i, nil
			if l := rows.at(i); a.editing(w) != nil || strings.TrimSpace(l.Text()) != "" {
				row = []rune(strings.Repeat(" ", l.PrefixWidth()) + l.Text())
			}
		}
		return row
	}}
	cur := min(w.Cur, t.N-1)
	p := t.Move(buffers.Pos{Line: cur, Off: styled.RuneAt(t.Line(cur), w.Col)}, m, n)
	if p.Line != w.Cur {
		a.moveTo(w, p.Line)
	}
	w.Col = styled.Width(string(t.Line(p.Line)[:p.Off]))
	a.clampCol(w)
}

// findAgain is the last f F t or T for ; and the other way for ,. It is ""
// when there was none.
func (a *Editor) findAgain(k string) string {
	last := a.keys.lastFind
	if last == "" {
		return ""
	}
	kind := last[:1]
	if k == "," {
		kind = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[kind]
	}
	return kind + last[1:] + ";"
}

// motionKeys are the keys that have the name of another motion.
var motionKeys = map[string]string{"<Left>": "h", "<Right>": "l", "<Down>": "j", "<Up>": "k"}

// motionBinds are the keys that move the cursor over text.
func (a *Editor) motionBinds(binds map[string]func(int)) {
	for _, m := range []string{"h", "l", "0", "^", "$", "w", "b", "e", "W", "B", "E", "{", "}", "%"} {
		binds[m] = func(n int) { a.along(m, n) }
	}
	binds["<Left>"], binds["<Right>"] = binds["h"], binds["l"]
	for _, f := range []string{"f", "F", "t", "T"} {
		binds[f] = func(n int) {
			a.keys.waiting = func(r rune) {
				a.keys.lastFind = f + string(r)
				a.along(a.keys.lastFind, n)
			}
		}
	}
	for _, k := range []string{";", ","} {
		binds[k] = func(n int) { a.along(a.findAgain(k), n) }
	}
}

// changeBinds are the operators, and the keys that change text at once.
func (a *Editor) changeBinds(binds map[string]func(int)) {
	for _, op := range []byte("dcy") {
		binds[string(op)] = func(n int) { a.operator(op, n) }
	}
	for _, k := range []string{"D", "p", "P", "u", "<C-r>", "J", "s", "S", "C"} {
		binds[k] = func(n int) { a.editNormal(k, n) }
	}
	binds["X"] = func(n int) {
		if a.mode == modeVisual && a.editing(a.cur) != nil {
			a.cur.vmode = 'V'
			a.editVisual("d")
			return
		}
		a.editNormal("X", n)
	}
	binds["x"] = func(n int) {
		if a.mode == modeVisual && a.editing(a.cur) != nil {
			a.editVisual("x")
			return
		}
		a.editNormal("x", n)
	}
}

// operator takes the selection in Visual; in Normal it waits for a motion or
// a text object.
func (a *Editor) operator(op byte, n int) {
	switch {
	case a.mode != modeVisual:
		a.keys.op, a.keys.opCount = op, n
	case op == 'y':
		a.yankVisual()
	case a.editing(a.cur) != nil:
		a.editVisual(string(op))
	}
}

// operand is the key after an operator: a motion, the start of a text object,
// or the operator again for whole lines. Any other key drops the operator.
func (a *Editor) operand(k string) {
	s := &a.keys
	typed, op, n := s.typed()+k, s.op, s.opCount
	switch {
	case n == 0:
		n = s.count
	case s.count > 0:
		n = min(n*s.count, maxCount)
	}
	s.op, s.opCount, s.count = 0, 0, 0
	switch k {
	case "f", "F", "t", "T":
		s.waiting = func(r rune) {
			s.lastFind = k + string(r)
			a.editNormal(string(op)+s.lastFind, n)
		}
	case "i", "a", "g":
		s.waiting = func(r rune) { a.editNormal(string(op)+k+string(r), n) }
	case ";", ",":
		a.editNormal(string(op)+a.findAgain(k), n)
	case "o", "p":
		if op == 'd' {
			a.host.DiffTake()
		}
	default:
		if m, ok := motionKeys[k]; ok {
			k = m
		}
		a.editNormal(string(op)+k, n)
	}
	if s.waiting != nil {
		s.waitKeys = typed
	}
}

// typed is the command so far, as typed.
func (s *keyState) typed() string {
	keys := typedKeys(strings.Join(s.pending, ""), s.count)
	if s.op != 0 {
		keys = typedKeys(string(s.op), s.opCount) + keys
	}
	return keys
}

// operate runs operator op on s, and reports whether it goes on in Insert.
func (a *Editor) operate(e *buffers.Editor, op byte, s buffers.Stretch) bool {
	from, to := s.From, s.To
	if s.Lines {
		from.Off, to.Off = 0, len(e.Src[to.Line])
	}
	if from == to && !s.Lines {
		if op == 'c' {
			e.SaveUndo()
		}
		e.Line, e.Off = from.Line, from.Off
		return op == 'c'
	}
	if op != 'y' {
		e.SaveUndo()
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

var shortOps = map[string]string{"x": "dl", "s": "cl", "X": "dh", "D": "d$", "C": "c$", "S": "cc"}

// editOp runs a Normal mode change on e's cursor line, n times.
func (a *Editor) editOp(e *buffers.Editor, k string, n int) (insert, ok bool) {
	count := n
	n = max(n, 1)
	history := func(done bool, end string) {
		a.keys.noRepeat = true
		if !done {
			a.host.Notify("already at "+end+" change", a.th.Fg3)
		}
	}
	if long, ok := shortOps[k]; ok {
		k = long
	}
	switch k {
	case "p", "P":
		e.SaveUndo()
		e.Put(k == "p")
		// The cursor is on the last rune pasted, or on the first line.
		for range n - 1 {
			e.Put(!e.Reg.Lines)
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
		s, ok := e.Target(k[0], k[1:], count)
		if !ok {
			return false, false
		}
		return a.operate(e, k[0], s), true
	}
	return false, true
}

// visualOp runs k on the selection from p1 to p2.
func (a *Editor) visualOp(e *buffers.Editor, p1, p2 buffers.Pos, vmode rune, k string) bool {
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
func (a *Editor) rowText(w *Window) *buffers.Editor {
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
func (a *Editor) cellPos(w *Window, row, col int) buffers.Pos {
	rows := a.rows(w)
	if row < 0 || row >= rows.len() {
		return buffers.Pos{}
	}
	return buffers.Pos{Line: row, Off: styled.RuneAt([]rune(rows.at(row).Text()), max(col-rows.at(row).PrefixWidth(), 0))}
}

// insertOrObject is i and a: Insert, or a text object in Visual.
func (a *Editor) insertOrObject(k rune) {
	if a.mode == modeVisual {
		a.keys.waiting = func(r rune) { a.selectObject(string(k), r) }
		return
	}
	a.insert(k)
}

// selectObject grows the selection to a text object of the cursor's row.
func (a *Editor) selectObject(ia string, r rune) {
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
func (a *Editor) yankVisual() {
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
func (a *Editor) yankBlock(w *Window) {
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

func (a *Editor) yank() {
	if a.mode == modeVisual {
		a.yankVisual()
		return
	}
	a.editNormal("yy", 1)
}
