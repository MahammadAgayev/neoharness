package tui

import (
	"slices"
	"strings"

	"github.com/rivo/uniseg"
)

// stretch is a stretch of text: from from up to to, or the whole lines of both.
type stretch struct {
	from, to pos
	lines    bool
}

// steps are the motions that go n times from rune i of a line to another.
var steps = map[string]func(l []rune, i int) int{
	"w": wordFwd, "b": wordBack, "e": wordEnd,
	"0": func([]rune, int) int { return 0 },
	"^": func(l []rune, _ int) int { return firstNonBlank(l) },
	"$": func(l []rune, _ int) int { return len(l) },
}

// dest is where motion m takes rune i of l, n times. incl says an operator
// takes the rune there too. f F t T come with their rune, and a ; after it
// when the find repeats.
func dest(l []rune, i int, m string, n int) (j int, incl, ok bool) {
	if m == "h" || m == "l" {
		if m == "h" {
			n = -n
		}
		return graphemeStep(l, i, n), false, true
	}
	if step := steps[m]; step != nil {
		for range n {
			i = step(l, i)
		}
		return i, m == "e", true
	}
	if m == "%" {
		j, ok = matchBracket(l, i)
		return j, true, ok
	}
	rs := []rune(m)
	if len(rs) < 2 || !strings.ContainsRune("fFtT", rs[0]) {
		return i, false, false
	}
	j, ok = findRune(l, i, byte(rs[0]), rs[1], n, len(rs) > 2)
	return j, rs[0] == 'f' || rs[0] == 't', ok
}

func graphemeStep(l []rune, at, n int) int {
	bounds := []int{0}
	g := uniseg.NewGraphemes(string(l))
	for g.Next() {
		bounds = append(bounds, bounds[len(bounds)-1]+len(g.Runes()))
	}
	i, exact := slices.BinarySearch(bounds, at)
	if !exact && n > 0 {
		i--
	}
	return bounds[i+max(-i, min(n, len(bounds)-1-i))]
}

// scan steps from p, forward when d is 1 and back when it is -1, over any
// number of lines, to the first rune want that no rune nest opened before it.
func scan(src [][]rune, p pos, d int, want, nest rune) (pos, bool) {
	for depth := 0; ; {
		p.off += d
		for p.off < 0 || p.off >= len(src[p.line]) {
			if p.line += d; p.line < 0 || p.line >= len(src) {
				return p, false
			}
			p.off = 0
			if d < 0 {
				p.off = len(src[p.line]) - 1
			}
		}
		switch src[p.line][p.off] {
		case nest:
			depth++
		case want:
			if depth == 0 {
				return p, true
			}
			depth--
		}
	}
}

// matchBracket finds the bracket that matches the first one at i or after it.
func matchBracket(l []rune, i int) (int, bool) {
	for ; i < len(l); i++ {
		for _, pair := range [][2]rune{{'(', ')'}, {'[', ']'}, {'{', '}'}} {
			switch l[i] {
			case pair[0]:
				p, ok := scan([][]rune{l}, pos{0, i}, 1, pair[1], pair[0])
				return p.off, ok
			case pair[1]:
				p, ok := scan([][]rune{l}, pos{0, i}, -1, pair[0], pair[1])
				return p.off, ok
			}
		}
	}
	return 0, false
}

// along moves the cursor in its row by a motion.
func (a *App) along(m string, n int) {
	w := a.cur
	l := a.line(w)
	rs := []rune(strings.Repeat(" ", l.prefixWidth()) + l.Text())
	if j, _, ok := dest(rs, runeAt(rs, w.Col), m, max(n, 1)); ok {
		w.Col = width(string(rs[:min(j, len(rs))]))
		a.clampCol(w)
	}
}

// find runs f F t or T, after an operator if one came first.
func (a *App) find(f string, r rune, n int) {
	a.lastFind = f[len(f)-1:] + string(r)
	if len(f) > 1 {
		a.editNormal(f[:1]+a.lastFind, n)
		return
	}
	a.along(a.lastFind, n)
}

func (a *App) findAgain(reverse bool, n int) {
	if a.lastFind == "" {
		return
	}
	kind := a.lastFind[:1]
	if reverse {
		kind = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[kind]
	}
	a.along(kind+a.lastFind[1:]+";", n)
}

// motionBinds are the keys that move the cursor in its row.
func (a *App) motionBinds(binds map[string]func(int)) {
	for k, m := range map[string]string{"h": "h", "<Left>": "h", "l": "l", "<Right>": "l", "0": "0", "$": "$", "w": "w", "b": "b", "e": "e", "%": "%"} {
		binds[k] = func(n int) { a.along(m, n) }
	}
	for _, f := range []string{"f", "F", "t", "T"} {
		binds[f] = func(n int) { a.waiting = func(r rune) { a.find(f, r, n) } }
	}
}

// operatorBinds are the keys that change text: each operator with each
// motion and text object, and the short forms of some of them.
func (a *App) operatorBinds(binds map[string]func(int)) {
	motions := []string{"w", "e", "b", "$", "0", "^", "%", "iw", "aw", "ip", "ap", "j", "k", "G", "gg"}
	for obj := range textObjects {
		motions = append(motions, "i"+string(obj), "a"+string(obj))
	}
	for _, op := range []string{"d", "c", "y"} {
		for _, f := range []string{"f", "F", "t", "T"} {
			binds[op+f] = func(n int) { a.waiting = func(r rune) { a.find(op+f, r, n) } }
		}
		for _, m := range append(slices.Clone(motions), op) {
			binds[op+m] = func(n int) { a.editNormal(op+m, n) }
		}
	}
	for _, k := range []string{"x", "D", "p", "P", "u", "<C-r>", "J", "s", "S", "C"} {
		binds[k] = func(n int) { a.editNormal(k, n) }
	}
}

// target is the text operator op takes with motion or text object m, n times
// from the cursor. It is false when the motion has nowhere to go, as j on the
// last line.
func (e *Editor) target(op byte, m string, n int) (stretch, bool) {
	at, l, last := e.Line, e.Src[e.Line], len(e.Src)-1
	// lines takes the lines a to b; in takes runes a to b of the cursor line.
	lines := func(a, b int, ok bool) (stretch, bool) {
		return stretch{pos{max(a, 0), 0}, pos{min(b, last), 0}, true}, ok
	}
	in := func(a, b int) (stretch, bool) { return stretch{from: pos{at, a}, to: pos{at, min(b, len(l))}}, true }
	switch m {
	case string(op):
		return lines(at, at+n-1, true)
	case "j":
		return lines(at, at+n, at < last)
	case "k":
		return lines(at-n, at, at > 0)
	case "G":
		return lines(at, last, true)
	case "gg":
		return lines(0, at, true)
	case "ip", "ap":
		a, b := paragraph(last+1, at, m == "ap", func(i int) bool { return strings.TrimSpace(string(e.Src[i])) == "" })
		return lines(a, b, true)
	case "iw":
		return in(innerWord(l, e.Off))
	case "aw":
		return in(aroundWord(l, e.Off))
	}
	if len(m) == 2 && (m[0] == 'i' || m[0] == 'a') {
		if pair, ok := textObjects[m[1]]; ok {
			return e.object(m[0] == 'a', pair)
		}
	}
	if m == "w" && op == 'c' && e.Off < len(l) && runeClass(l[e.Off]) != 0 {
		_, end := innerWord(l, e.Off)
		for range n - 1 {
			end = wordEnd(l, end-1) + 1
		}
		return in(e.Off, end)
	}
	j, incl, ok := dest(l, e.Off, m, n)
	a, b := min(e.Off, j), max(e.Off, j)
	if incl {
		b++
	}
	s, _ := in(a, b)
	return s, ok
}

// object is the text inside a pair of quotes or brackets that hold the
// cursor, or with them when outer is set. Inside brackets on other lines,
// whose own lines hold nothing else, it is the whole lines between them, as
// in Vim.
func (e *Editor) object(outer bool, pair [2]rune) (stretch, bool) {
	o, c, ok := e.around(pair[0], pair[1])
	if !ok || outer {
		return stretch{from: o, to: pos{c.line, c.off + 1}}, ok
	}
	o.off++
	if o.line < c.line && o.off == len(e.Src[o.line]) && strings.TrimSpace(string(e.Src[c.line][:c.off])) == "" {
		return stretch{pos{o.line + 1, 0}, pos{c.line - 1, 0}, true}, o.line+1 < c.line
	}
	return stretch{from: o, to: c}, true
}

// around finds the quotes of the line, or the brackets of any lines, that
// hold the cursor.
func (e *Editor) around(open, close rune) (o, c pos, ok bool) {
	if open == close {
		a, b, ok := quoted(e.Src[e.Line], e.Off, open)
		return pos{e.Line, a}, pos{e.Line, b}, ok
	}
	l, from := e.Src[e.Line], e.cursor()
	from.off = min(from.off, max(len(l)-1, 0))
	if from.off >= len(l) || l[from.off] != close {
		from.off++
	}
	if o, ok = scan(e.Src, from, -1, open, close); ok {
		c, ok = scan(e.Src, o, 1, close, open)
	}
	return o, c, ok
}

// operate runs operator op on s, and reports whether it goes on in Insert.
func (a *App) operate(e *Editor, op byte, s stretch) bool {
	if op != 'y' {
		e.save()
	}
	from, to := s.from, s.to
	if s.lines {
		from.off, to.off = 0, len(e.Src[to.line])
	}
	if from == to && !s.lines {
		e.Line, e.Off = from.line, from.off
		return op == 'c'
	}
	text := e.text(from, to)
	n := to.line - from.line + 1
	if op == 'y' && e.screen != nil {
		text, n = e.screenText(from, to, s.lines)
	}
	*e.reg = register{text, s.lines}
	switch {
	case op == 'y':
		if e.Line = from.line; !s.lines {
			e.Off = from.off
		}
		a.clip(e.reg.text, n)
	case op == 'd' && s.lines:
		e.cutLines(from.line, to.line)
	default:
		e.remove(from, to)
	}
	return op == 'c'
}

// screenText is the text of the rows from a up to b, and how many lines it
// has: rows that only the width broke are one line again.
func (e *Editor) screenText(a, b pos, lines bool) (string, int) {
	var out []string
	for i := a.line; i <= b.line; i++ {
		row, l := e.Src[i], e.screen[i]
		if i == b.line {
			row = row[:b.off]
		}
		if i == a.line {
			row = row[a.off:]
		}
		switch {
		case l.Wrapped && i > a.line:
			out[len(out)-1] += l.Gap + string(row)
		case !l.Wrapped && (lines || i > a.line):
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
func (a *App) editOp(e *Editor, k string, n int) (insert, ok bool) {
	n = max(n, 1)
	history := func(from, to *[]snapshot, end string) {
		a.noRepeat = true
		if !e.step(from, to) {
			a.notify("already at "+end+" change", a.th.Fg3)
		}
	}
	if long, ok := shortOps[k]; ok {
		k = long
	}
	switch k {
	case "p", "P":
		e.save()
		for range n {
			e.put(k == "p")
		}
	case "J":
		e.save()
		for range max(n-1, 1) {
			e.join()
		}
	case "u":
		history(&e.undo, &e.redo, "oldest")
	case "<C-r>":
		history(&e.redo, &e.undo, "newest")
	default:
		s, ok := e.target(k[0], k[1:], n)
		if !ok {
			return false, false
		}
		return a.operate(e, k[0], s), true
	}
	return false, true
}

// visualOp runs k on the selection from p1 to p2.
func (a *App) visualOp(e *Editor, p1, p2 pos, vmode rune, k string) bool {
	if p2.before(p1) {
		p1, p2 = p2, p1
	}
	if k == "x" {
		k = "d"
	}
	if vmode == vBlock {
		return a.blockOp(e, p1.line, p2.line, min(p1.off, p2.off), max(p1.off, p2.off)+1, k)
	}
	if vmode == 'V' {
		e.Off = 0
		return a.operate(e, k[0], stretch{p1, p2, true})
	}
	if p2.off++; p2.off > len(e.Src[p2.line]) {
		if p2.off--; p2.line+1 < len(e.Src) {
			p2 = pos{p2.line + 1, 0}
		}
	}
	return a.operate(e, k[0], stretch{p1, p2, false})
}

// rowText is the rows of w as text, for the motions and yanks of a buffer
// with no text of its own.
func (a *App) rowText(w *Window) *Editor {
	e := &Editor{reg: &a.reg, screen: a.rows(w)}
	for _, l := range e.screen {
		e.Src = append(e.Src, []rune(l.Text()))
	}
	if len(e.Src) == 0 {
		e.Src, e.screen = [][]rune{nil}, []Line{{}}
	}
	p := a.cellPos(w, w.Cur, w.Col)
	e.Line, e.Off = p.line, p.off
	return e
}

// cellPos is the rune of w's row at a column.
func (a *App) cellPos(w *Window, row, col int) pos {
	rows := a.rows(w)
	if row < 0 || row >= len(rows) {
		return pos{}
	}
	return pos{row, runeAt([]rune(rows[row].Text()), max(col-rows[row].prefixWidth(), 0))}
}

// selectObject grows the selection to a text object of the cursor's row.
func (a *App) selectObject(ia string, r rune) {
	w := a.cur
	e := a.rowText(w)
	if r == 'p' {
		s, _ := e.target('v', ia+"p", 1)
		w.vLine, w.Cur, w.vmode = s.from.line, s.to.line, 'V'
		return
	}
	row := &Editor{Src: e.Src[e.Line : e.Line+1], Off: e.Off}
	s, ok := row.target('v', ia+string(r), 1)
	if !ok || s.from == s.to || !strings.ContainsRune("w", r) && r > 127 {
		return
	}
	pre, l := a.line(w).prefixWidth(), row.Src[0]
	w.vLine, w.vCol = w.Cur, pre+width(string(l[:s.from.off]))
	w.Col = pre + width(string(l[:s.to.off])) - 1
	w.vmode = 'v'
}

// yankVisual yanks the selection of any buffer. A transcript or a document
// has no text of its own, so it yanks from its rows.
func (a *App) yankVisual() {
	w := a.cur
	switch {
	case w.inPrompt || a.mode == modeVisual && w.Buf.Edit != nil:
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
	rows := a.rows(w)
	l1, l2 := min(w.vLine, w.Cur), max(w.vLine, w.Cur)
	c1, c2 := min(w.vCol, w.Col), max(w.vCol, w.Col)
	var parts []string
	for i := l1; i <= l2 && i < len(rows); i++ {
		pre := rows[i].prefixWidth()
		parts = append(parts, cellSlice(rows[i].Text(), max(c1-pre, 0), max(c2-pre+1, 0)))
	}
	a.reg = register{text: strings.Join(parts, "\n")}
	a.clip(a.reg.text, l2-l1+1)
}

// cellSlice is the runes of s that lie in cells from up to to.
func cellSlice(s string, from, to int) string {
	var b strings.Builder
	c := 0
	for _, r := range s {
		rw := width(string(r))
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
