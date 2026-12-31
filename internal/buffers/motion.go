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

// Text is the lines a motion goes over: a file's, or the rows of a chat.
type Text struct {
	N    int
	Line func(i int) []rune
}

// text is e's lines, without the empty one after a file's last line break: Vim
// has no such line, so a motion does not go there. In a prompt it is a line.
func (e *Editor) text() Text {
	n := len(e.Src)
	if e.file != nil && n > 1 && len(e.Src[n-1]) == 0 && e.Line < n-1 {
		n--
	}
	return Text{n, func(i int) []rune { return e.Src[i] }}
}

// motion goes from a place to another, n times; n is 0 with no count. An
// operator takes the text between, with the rune at the far end when incl is
// set, or the whole lines. When ok is false the operator does nothing.
type motion struct {
	to          func(t Text, p Pos, n int) (to Pos, ok bool)
	incl, lines bool
}

// motions are the ones with a fixed key; f F t T come with their rune.
var motions = map[string]motion{
	"h": {to: func(t Text, p Pos, n int) (Pos, bool) {
		return Pos{p.Line, graphemeStep(t.Line(p.Line), p.Off, -max(n, 1))}, true
	}},
	"l": {to: func(t Text, p Pos, n int) (Pos, bool) {
		return Pos{p.Line, graphemeStep(t.Line(p.Line), p.Off, max(n, 1))}, true
	}},
	"0": {to: func(_ Text, p Pos, _ int) (Pos, bool) { return Pos{p.Line, 0}, true }},
	"^": {to: func(t Text, p Pos, _ int) (Pos, bool) { return Pos{p.Line, FirstNonBlank(t.Line(p.Line))}, true }},
	"$": {incl: true, to: func(t Text, p Pos, n int) (Pos, bool) {
		ok := n < 2 || p.Line < t.N-1
		p.Line = min(p.Line+max(n, 1)-1, t.N-1)
		return Pos{p.Line, max(len(t.Line(p.Line))-1, 0)}, ok
	}},
	"w": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordFwd(p, n, false, false), true }},
	"W": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordFwd(p, n, true, false), true }},
	"b": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordBack(p, n, false) }},
	"B": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordBack(p, n, true) }},
	"e": {incl: true, to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordEnd(p, n, false, false), true }},
	"E": {incl: true, to: func(t Text, p Pos, n int) (Pos, bool) { return t.wordEnd(p, n, true, false), true }},
	"}": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.paragraph(p, n, 1) }},
	"{": {to: func(t Text, p Pos, n int) (Pos, bool) { return t.paragraph(p, n, -1) }},
	"%": {incl: true, to: func(t Text, p Pos, _ int) (Pos, bool) { return t.matchBracket(p) }},
	"j": {lines: true, to: func(t Text, p Pos, n int) (Pos, bool) {
		return Pos{min(p.Line+max(n, 1), t.N-1), p.Off}, p.Line < t.N-1
	}},
	"k":  {lines: true, to: func(_ Text, p Pos, n int) (Pos, bool) { return Pos{max(p.Line-max(n, 1), 0), p.Off}, p.Line > 0 }},
	"gg": {lines: true, to: func(t Text, _ Pos, n int) (Pos, bool) { return Pos{min(max(n, 1), t.N) - 1, 0}, true }},
	"G": {lines: true, to: func(t Text, _ Pos, n int) (Pos, bool) {
		if n == 0 {
			n = t.N
		}
		return Pos{min(n, t.N) - 1, 0}, true
	}},
}

// motionOf is the motion m, false when there is none. f F t T come with their
// rune, and a ; after it when the find repeats.
func motionOf(m string) (motion, bool) {
	if mo, ok := motions[m]; ok {
		return mo, true
	}
	rs := []rune(m)
	if len(rs) < 2 || !strings.ContainsRune("fFtT", rs[0]) {
		return motion{}, false
	}
	return motion{incl: rs[0] == 'f' || rs[0] == 't', to: func(t Text, p Pos, n int) (Pos, bool) {
		j, ok := findRune(t.Line(p.Line), p.Off, byte(rs[0]), rs[1], max(n, 1), len(rs) > 2)
		return Pos{p.Line, j}, ok
	}}, true
}

// Move is where motion m takes the cursor from p.
func (t Text) Move(p Pos, m string, n int) Pos {
	mo, ok := motionOf(m)
	if !ok {
		return p
	}
	p, _ = mo.to(t, p, n)
	// The cursor sits on a character, not after the last one.
	if l := t.Line(p.Line); p.Off >= len(l) {
		p.Off = graphemeStep(l, len(l), -1)
	}
	return p
}

// Move is where motion m takes the cursor.
func (e *Editor) Move(m string, n int) Pos { return e.text().Move(e.Cursor(), m, n) }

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
func (t Text) scan(p Pos, d int, want, nest rune) (Pos, bool) {
	l := t.Line(p.Line)
	for depth := 0; ; {
		p.Off += d
		for p.Off < 0 || p.Off >= len(l) {
			if p.Line += d; p.Line < 0 || p.Line >= t.N {
				return p, false
			}
			l = t.Line(p.Line)
			p.Off = 0
			if d < 0 {
				p.Off = len(l) - 1
			}
		}
		switch l[p.Off] {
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

// matchBracket finds the bracket that matches the first one at p or after it
// in its line.
func (t Text) matchBracket(p Pos) (Pos, bool) {
	l := t.Line(p.Line)
	for i := p.Off; i < len(l); i++ {
		for _, pair := range [][2]rune{{'(', ')'}, {'[', ']'}, {'{', '}'}} {
			d, want := 1, pair[1]
			switch l[i] {
			case pair[0]:
			case pair[1]:
				d, want = -1, pair[0]
			default:
				continue
			}
			if to, ok := t.scan(Pos{p.Line, i}, d, want, l[i]); ok {
				return to, true
			}
			return p, false
		}
	}
	return p, false
}

// class is the class of the rune at p. The end of a line is a space, and all
// other signs are one class when big is set, as for W B E.
func (t Text) class(p Pos, big bool) int {
	l := t.Line(p.Line)
	if p.Off >= len(l) {
		return 0
	}
	if c := runeClass(l[p.Off]); c == 0 || !big {
		return c
	}
	return 1
}

// next and back go one rune on, over the end of a line, which counts as one.
func (t Text) next(p Pos) (Pos, bool) {
	if p.Off < len(t.Line(p.Line)) {
		return Pos{p.Line, p.Off + 1}, true
	}
	if p.Line >= t.N-1 {
		return p, false
	}
	return Pos{p.Line + 1, 0}, true
}

func (t Text) back(p Pos) (Pos, bool) {
	if p.Off > 0 {
		return Pos{p.Line, p.Off - 1}, true
	}
	if p.Line == 0 {
		return p, false
	}
	return Pos{p.Line - 1, len(t.Line(p.Line - 1))}, true
}

// wordFwd is w: the start of the next word; an empty line is a word too. For
// an operator the last word ends with its line.
func (t Text) wordFwd(p Pos, n int, big, op bool) Pos {
	for n = max(n, 1); n > 0; n-- {
		c, line := t.class(p, big), p.Line
		q, ok := t.next(p)
		if !ok {
			return p
		}
		p = q
		for c != 0 && t.class(p, big) == c {
			p.Off++
		}
		if op && n == 1 && (p.Line > line || p.Off >= len(t.Line(line))) {
			return p
		}
		for t.class(p, big) == 0 && len(t.Line(p.Line)) > 0 {
			if q, ok = t.next(p); !ok {
				return p
			}
			p = q
			if op && n == 1 && p.Off >= len(t.Line(p.Line)) {
				return p
			}
		}
	}
	return p
}

// wordBack is b: the start of this word, or of the one before.
func (t Text) wordBack(p Pos, n int, big bool) (Pos, bool) {
	for n = max(n, 1); n > 0; n-- {
		q, ok := t.back(p)
		if !ok {
			return p, false
		}
		p = q
		for t.class(p, big) == 0 && len(t.Line(p.Line)) > 0 {
			if q, ok = t.back(p); !ok {
				return p, true
			}
			p = q
		}
		for c := t.class(p, big); c != 0 && p.Off > 0 && t.class(Pos{p.Line, p.Off - 1}, big) == c; {
			p.Off--
		}
		if p == (Pos{}) {
			return p, true
		}
	}
	return p, true
}

// wordEnd is e: the last rune of this word, or of the next. With stay, for
// cw, it does not leave the word whose last rune it is on.
func (t Text) wordEnd(p Pos, n int, big, stay bool) Pos {
	for n = max(n, 1); n > 0; n-- {
		c := t.class(p, big)
		q, ok := t.next(p)
		if !ok {
			return p
		}
		if stay && c != 0 && t.class(q, big) != c {
			stay = false
			continue
		}
		p, stay = q, false
		for t.class(p, big) == 0 {
			if q, ok = t.next(p); !ok {
				return p
			}
			p = q
		}
		for c = t.class(p, big); t.class(Pos{p.Line, p.Off + 1}, big) == c; {
			p.Off++
		}
	}
	return p
}

// paragraph is } (d 1) and { (d -1): the next empty line after text, else the
// end or the start of the text.
func (t Text) paragraph(p Pos, n, d int) (Pos, bool) {
	at := p.Line
	for n = max(n, 1); n > 0; n-- {
		for text := false; ; at += d {
			empty := len(t.Line(at)) == 0
			if empty && text {
				break
			}
			text = text || !empty
			if at+d >= 0 && at+d < t.N {
				continue
			}
			if n > 1 {
				return p, false
			}
			if d > 0 {
				return Pos{at, len(t.Line(at))}, true
			}
			break
		}
	}
	return Pos{at, 0}, true
}

// Target is the text operator op takes with motion or text object m, n times
// from the cursor; n is 0 with no count. It is false when the motion has
// nowhere to go, as j on the last line.
func (e *Editor) Target(op byte, m string, n int) (Stretch, bool) {
	t, p, l := e.text(), e.Cursor(), e.Src[e.Line]
	lines := func(a, b int) Stretch { return Stretch{Pos{a, 0}, Pos{b, 0}, true} }
	in := func(a, b int) Stretch { return Stretch{From: Pos{p.Line, a}, To: Pos{p.Line, b}} }
	switch m {
	case string(op):
		return lines(p.Line, min(p.Line+max(n, 1), t.N)-1), n < 2 || p.Line < t.N-1
	case "ip", "ap":
		return lines(paragraph(t.N, p.Line, m == "ap", func(i int) bool { return strings.TrimSpace(string(e.Src[i])) == "" })), true
	case "iw":
		return in(innerWord(l, e.Off)), true
	case "aw":
		return in(aroundWord(l, e.Off)), true
	}
	if len(m) == 2 && (m[0] == 'i' || m[0] == 'a') {
		if pair, ok := TextObjects[m[1]]; ok {
			return e.object(m[0] == 'a', pair)
		}
	}
	mo, ok := motionOf(m)
	if !ok {
		return Stretch{}, false
	}
	if big := m == "W"; big || m == "w" {
		if op == 'c' && t.class(p, big) != 0 {
			// cw stops at the end of the word, as ce does.
			mo.incl = true
			mo.to = func(t Text, p Pos, n int) (Pos, bool) { return t.wordEnd(p, n, big, true), true }
		} else {
			mo.to = func(t Text, p Pos, n int) (Pos, bool) { return t.wordFwd(p, n, big, true), true }
		}
	}
	from := p
	to, ok := mo.to(t, p, n)
	if to.Before(from) {
		from, to = to, from
	}
	if mo.lines {
		return lines(from.Line, to.Line), ok
	}
	if mo.incl {
		to.Off = graphemeStep(t.Line(to.Line), to.Off, 1)
	}
	return e.wholeLines(op, Stretch{From: from, To: to}, mo.incl), ok
}

// wholeLines is s as Vim's operators take it when it goes over lines. One
// that ends before the first column of a line ends with the line before. It
// is whole lines when it starts in the indent and ends that way, or when d
// would leave only a blank line.
func (e *Editor) wholeLines(op byte, s Stretch, incl bool) Stretch {
	if s.From.Line == s.To.Line {
		return s
	}
	blank := func(l []rune) bool { return strings.TrimSpace(string(l)) == "" }
	indent := blank(e.Src[s.From.Line][:s.From.Off])
	if s.To.Off == 0 && !incl {
		s.To = Pos{s.To.Line - 1, len(e.Src[s.To.Line-1])}
		s.Lines = indent
	} else if op == 'd' && indent && blank(e.Src[s.To.Line][s.To.Off:]) {
		s.Lines = true
	}
	return s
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
	t := Text{len(e.Src), func(i int) []rune { return e.Src[i] }}
	if o, ok = t.scan(from, -1, open, close); ok {
		c, ok = t.scan(o, 1, close, open)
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
