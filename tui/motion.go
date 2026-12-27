package tui

import "strings"

// steps are the motions that go n times from rune i of a line to another.
var steps = map[string]func(l []rune, i int) int{
	"h": func(_ []rune, i int) int { return max(i-1, 0) },
	"l": func(l []rune, i int) int { return min(i+1, len(l)) },
	"w": wordFwd, "b": wordBack, "e": wordEnd,
	"0": func([]rune, int) int { return 0 },
	"^": func(l []rune, _ int) int { return firstNonBlank(l) },
	"$": func(l []rune, _ int) int { return len(l) },
}

// dest is where motion m takes rune i of l, n times. incl says an operator
// takes the rune there too. f F t T come with their rune, and a ; after it
// when the find repeats.
func dest(l []rune, i int, m string, n int) (j int, incl, ok bool) {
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
}
