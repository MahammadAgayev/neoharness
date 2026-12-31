package editor

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Along moves the cursor by a motion, over the text of a file or a prompt, or
// over the rows of the window.
func (ed *Editor) Along(m string, n int) {
	w := ed.Cur
	// 0 ^ $ stay in the row on screen when a long line wraps.
	if e := ed.editing(w); e != nil && !strings.Contains("0^$", m) {
		ed.FromWindow(w)
		ed.goTo(w, e.Move(m, n))
		return
	}
	rows := ed.Rows(w)
	if rows.Len() == 0 {
		return
	}
	// A motion reads one row many times.
	at, row := -1, []rune(nil)
	t := buffers.Text{N: rows.Len(), Line: func(i int) []rune {
		if i != at {
			at, row = i, nil
			if l := rows.At(i); ed.editing(w) != nil || strings.TrimSpace(l.Text()) != "" {
				row = []rune(strings.Repeat(" ", l.PrefixWidth()) + l.Text())
			}
		}
		return row
	}}
	cur := min(w.Cur, t.N-1)
	p := t.Move(buffers.Pos{Line: cur, Off: styled.RuneAt(t.Line(cur), w.Col)}, m, n)
	if p.Line != w.Cur {
		ed.MoveTo(w, p.Line)
	}
	w.Col = styled.Width(string(t.Line(p.Line)[:p.Off]))
	ed.ClampCol(w)
}

// findAgain is the last f F t or T for ; and the other way for ,. It is ""
// when there was none.
func (ed *Editor) findAgain(k string) string {
	last := ed.Keys.lastFind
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
func (ed *Editor) motionBinds(binds map[string]func(int)) {
	for _, m := range []string{"h", "l", "0", "^", "$", "w", "b", "e", "W", "B", "E", "{", "}", "%"} {
		binds[m] = func(n int) { ed.Along(m, n) }
	}
	binds["<Left>"], binds["<Right>"] = binds["h"], binds["l"]
	for _, f := range []string{"f", "F", "t", "T"} {
		binds[f] = func(n int) {
			ed.Keys.Waiting = func(r rune) {
				ed.Keys.lastFind = f + string(r)
				ed.Along(ed.Keys.lastFind, n)
			}
		}
	}
	for _, k := range []string{";", ","} {
		binds[k] = func(n int) { ed.Along(ed.findAgain(k), n) }
	}
}

// changeBinds are the operators, and the keys that change text at once.
func (ed *Editor) changeBinds(binds map[string]func(int)) {
	for _, op := range []byte("dcy") {
		binds[string(op)] = func(n int) { ed.operator(op, n) }
	}
	for _, k := range []string{"D", "p", "P", "u", "<C-r>", "J", "s", "S", "C"} {
		binds[k] = func(n int) { ed.editNormal(k, n) }
	}
	binds["X"] = func(n int) {
		if ed.Mode == ModeVisual && ed.editing(ed.Cur) != nil {
			ed.Cur.Vmode = 'V'
			ed.editVisual("d")
			return
		}
		ed.editNormal("X", n)
	}
	binds["x"] = func(n int) {
		if ed.Mode == ModeVisual && ed.editing(ed.Cur) != nil {
			ed.editVisual("x")
			return
		}
		ed.editNormal("x", n)
	}
}

// operator takes the selection in Visual; in Normal it waits for a motion or
// a text object.
func (ed *Editor) operator(op byte, n int) {
	switch {
	case ed.Mode != ModeVisual:
		ed.Keys.Op, ed.Keys.OpCount = op, n
	case op == 'y':
		ed.YankVisual()
	case ed.editing(ed.Cur) != nil:
		ed.editVisual(string(op))
	}
}

// operand is the key after an operator: a motion, the start of a text object,
// or the operator again for whole lines. Any other key drops the operator.
func (ed *Editor) operand(k string) {
	s := &ed.Keys
	typed, op, n := s.Typed()+k, s.Op, s.OpCount
	switch {
	case n == 0:
		n = s.Count
	case s.Count > 0:
		n = min(n*s.Count, maxCount)
	}
	s.Op, s.OpCount, s.Count = 0, 0, 0
	switch k {
	case "f", "F", "t", "T":
		s.Waiting = func(r rune) {
			s.lastFind = k + string(r)
			ed.editNormal(string(op)+s.lastFind, n)
		}
	case "i", "a", "g":
		s.Waiting = func(r rune) { ed.editNormal(string(op)+k+string(r), n) }
	case ";", ",":
		ed.editNormal(string(op)+ed.findAgain(k), n)
	case "o", "p":
		if op == 'd' {
			ed.host.DiffTake()
		}
	default:
		if m, ok := motionKeys[k]; ok {
			k = m
		}
		ed.editNormal(string(op)+k, n)
	}
	if s.Waiting != nil {
		s.WaitKeys = typed
	}
}

// Typed is the command so far, as typed.
func (s *keyState) Typed() string {
	keys := typedKeys(strings.Join(s.pending, ""), s.Count)
	if s.Op != 0 {
		keys = typedKeys(string(s.Op), s.OpCount) + keys
	}
	return keys
}

// operate runs operator op on s, and reports whether it goes on in Insert.
func (ed *Editor) operate(e *buffers.Editor, op byte, s buffers.Stretch) bool {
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
		ed.clip(e.Reg.Text, n)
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
func (ed *Editor) editOp(e *buffers.Editor, k string, n int) (insert, ok bool) {
	count := n
	n = max(n, 1)
	history := func(done bool, end string) {
		ed.Keys.noRepeat = true
		if !done {
			ed.host.Notify("already at "+end+" change", ed.Th.Fg3)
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
		return ed.operate(e, k[0], s), true
	}
	return false, true
}

// visualOp runs k on the selection from p1 to p2.
func (ed *Editor) visualOp(e *buffers.Editor, p1, p2 buffers.Pos, vmode rune, k string) bool {
	if p2.Before(p1) {
		p1, p2 = p2, p1
	}
	if k == "x" {
		k = "d"
	}
	if vmode == VBlock {
		return ed.blockOp(e, p1.Line, p2.Line, min(p1.Off, p2.Off), max(p1.Off, p2.Off)+1, k)
	}
	if vmode == 'V' {
		e.Off = 0
		return ed.operate(e, k[0], buffers.Stretch{From: p1, To: p2, Lines: true})
	}
	if p2.Off++; p2.Off > len(e.Src[p2.Line]) {
		if p2.Off--; p2.Line+1 < len(e.Src) {
			p2 = buffers.Pos{Line: p2.Line + 1, Off: 0}
		}
	}
	return ed.operate(e, k[0], buffers.Stretch{From: p1, To: p2, Lines: false})
}

// rowText is the rows of w as text, for the motions and yanks of a buffer
// with no text of its own.
func (ed *Editor) rowText(w *Window) *buffers.Editor {
	e := &buffers.Editor{Reg: &ed.Reg, Screen: ed.Rows(w).All()}
	for _, l := range e.Screen {
		e.Src = append(e.Src, []rune(l.Text()))
	}
	if len(e.Src) == 0 {
		e.Src, e.Screen = [][]rune{nil}, []styled.Line{{}}
	}
	p := ed.cellPos(w, w.Cur, w.Col)
	e.Line, e.Off = p.Line, p.Off
	return e
}

// cellPos is the rune of w's row at a column.
func (ed *Editor) cellPos(w *Window, row, col int) buffers.Pos {
	rows := ed.Rows(w)
	if row < 0 || row >= rows.Len() {
		return buffers.Pos{}
	}
	return buffers.Pos{Line: row, Off: styled.RuneAt([]rune(rows.At(row).Text()), max(col-rows.At(row).PrefixWidth(), 0))}
}

// insertOrObject is i and a: Insert, or a text object in Visual.
func (ed *Editor) insertOrObject(k rune) {
	if ed.Mode == ModeVisual {
		ed.Keys.Waiting = func(r rune) { ed.SelectObject(string(k), r) }
		return
	}
	ed.Insert(k)
}

// SelectObject grows the selection to a text object of the cursor's row.
func (ed *Editor) SelectObject(ia string, r rune) {
	w := ed.Cur
	e := ed.rowText(w)
	if r == 'p' {
		s, _ := e.Target('v', ia+"p", 1)
		w.VLine, w.Cur, w.Vmode = s.From.Line, s.To.Line, 'V'
		return
	}
	row := &buffers.Editor{Src: e.Src[e.Line : e.Line+1], Off: e.Off}
	s, ok := row.Target('v', ia+string(r), 1)
	if !ok || s.From == s.To || !strings.ContainsRune("w", r) && r > 127 {
		return
	}
	pre, l := ed.Line(w).PrefixWidth(), row.Src[0]
	w.VLine, w.VCol = w.Cur, pre+styled.Width(string(l[:s.From.Off]))
	w.Col = pre + styled.Width(string(l[:s.To.Off])) - 1
	w.Vmode = 'v'
}

// YankVisual yanks the selection of any buffer. A transcript or a document
// has no text of its own, so it yanks from its rows.
func (ed *Editor) YankVisual() {
	w := ed.Cur
	switch {
	case w.InPrompt || ed.Mode == ModeVisual && w.Buf.Edit() != nil:
		ed.editVisual("y")
		return
	case ed.Mode != ModeVisual:
		return
	}
	if w.Vmode == VBlock {
		ed.yankBlock(w)
	} else {
		ed.visualOp(ed.rowText(w), ed.cellPos(w, w.VLine, w.VCol), ed.cellPos(w, w.Cur, w.Col), w.Vmode, "y")
	}
	w.Vmode = 0
	ed.Mode = ModeNormal
}

// yankBlock yanks the columns of a block in rows. It cuts by column, not by
// rune, so a wide character counts for two, and stays out when it sticks
// out of the block.
func (ed *Editor) yankBlock(w *Window) {
	rows := ed.Rows(w).All()
	l1, l2 := min(w.VLine, w.Cur), max(w.VLine, w.Cur)
	c1, c2 := min(w.VCol, w.Col), max(w.VCol, w.Col)
	var parts []string
	for i := l1; i <= l2 && i < len(rows); i++ {
		pre := rows[i].PrefixWidth()
		parts = append(parts, cellSlice(rows[i].Text(), max(c1-pre, 0), max(c2-pre+1, 0)))
	}
	ed.Reg = buffers.Register{Text: strings.Join(parts, "\n")}
	ed.clip(ed.Reg.Text, l2-l1+1)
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

func (ed *Editor) Yank() {
	if ed.Mode == ModeVisual {
		ed.YankVisual()
		return
	}
	ed.editNormal("yy", 1)
}
