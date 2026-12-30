package buffers

import (
	"slices"
	"strings"

	"github.com/rivo/uniseg"
)

// Stretch is a stretch of text: from from up to to, or the whole lines of both.
type Stretch struct {
	From, To Pos
	Lines    bool
}

// steps are the motions that go n times from rune i of a line to another.
var steps = map[string]func(l []rune, i int) int{
	"w": wordFwd, "b": wordBack, "e": wordEnd,
	"0": func([]rune, int) int { return 0 },
	"^": func(l []rune, _ int) int { return FirstNonBlank(l) },
	"$": func(l []rune, _ int) int { return len(l) },
}

// Dest is where motion m takes rune i of l, n times. incl says an operator
// takes the rune there too. f F t T come with their rune, and a ; after it
// when the find repeats.
func Dest(l []rune, i int, m string, n int) (j int, incl, ok bool) {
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
func scan(src [][]rune, p Pos, d int, want, nest rune) (Pos, bool) {
	for depth := 0; ; {
		p.Off += d
		for p.Off < 0 || p.Off >= len(src[p.Line]) {
			if p.Line += d; p.Line < 0 || p.Line >= len(src) {
				return p, false
			}
			p.Off = 0
			if d < 0 {
				p.Off = len(src[p.Line]) - 1
			}
		}
		switch src[p.Line][p.Off] {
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
				p, ok := scan([][]rune{l}, Pos{0, i}, 1, pair[1], pair[0])
				return p.Off, ok
			case pair[1]:
				p, ok := scan([][]rune{l}, Pos{0, i}, -1, pair[0], pair[1])
				return p.Off, ok
			}
		}
	}
	return 0, false
}

// Target is the text operator op takes with motion or text object m, n times
// from the cursor. It is false when the motion has nowhere to go, as j on the
// last line.
func (e *Editor) Target(op byte, m string, n int) (Stretch, bool) {
	at, l, last := e.Line, e.Src[e.Line], len(e.Src)-1
	// lines takes the lines a to b; in takes runes a to b of the cursor line.
	lines := func(a, b int, ok bool) (Stretch, bool) {
		return Stretch{Pos{max(a, 0), 0}, Pos{min(b, last), 0}, true}, ok
	}
	in := func(a, b int) (Stretch, bool) { return Stretch{From: Pos{at, a}, To: Pos{at, min(b, len(l))}}, true }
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
		if pair, ok := TextObjects[m[1]]; ok {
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
	j, incl, ok := Dest(l, e.Off, m, n)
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
func (e *Editor) object(outer bool, pair [2]rune) (Stretch, bool) {
	o, c, ok := e.around(pair[0], pair[1])
	if !ok || outer {
		return Stretch{From: o, To: Pos{c.Line, c.Off + 1}}, ok
	}
	o.Off++
	if o.Line < c.Line && o.Off == len(e.Src[o.Line]) && strings.TrimSpace(string(e.Src[c.Line][:c.Off])) == "" {
		return Stretch{Pos{o.Line + 1, 0}, Pos{c.Line - 1, 0}, true}, o.Line+1 < c.Line
	}
	return Stretch{From: o, To: c}, true
}

// around finds the quotes of the line, or the brackets of any lines, that
// hold the cursor.
func (e *Editor) around(open, close rune) (o, c Pos, ok bool) {
	if open == close {
		a, b, ok := quoted(e.Src[e.Line], e.Off, open)
		return Pos{e.Line, a}, Pos{e.Line, b}, ok
	}
	l, from := e.Src[e.Line], e.Cursor()
	from.Off = min(from.Off, max(len(l)-1, 0))
	if from.Off >= len(l) || l[from.Off] != close {
		from.Off++
	}
	if o, ok = scan(e.Src, from, -1, open, close); ok {
		c, ok = scan(e.Src, o, 1, close, open)
	}
	return o, c, ok
}

// findRune is where f F t T with r land from i, the nth match: f on it, t
// just before it, F and T the same backwards. again (; and ,) makes t skip
// a match right next to the cursor, so it goes on to the next one.
func findRune(l []rune, i int, kind byte, r rune, n int, again bool) (int, bool) {
	step, from := 1, i+1
	if kind == 'F' || kind == 'T' {
		step, from = -1, i-1
	}
	if again && (kind == 't' || kind == 'T') {
		from += step
	}
	for j := from; j >= 0 && j < len(l); j += step {
		if l[j] != r {
			continue
		}
		if n--; n > 0 {
			continue
		}
		switch kind {
		case 't':
			return j - 1, true
		case 'T':
			return j + 1, true
		}
		return j, true
	}
	return i, false
}
