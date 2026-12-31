package styled

import (
	"regexp"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Span is a run of text in one style.
type Span struct {
	Text  string
	Style tcell.Style
}

// Line is one screen line of a buffer.
type Line struct {
	// Prefix is decoration drawn before the text: a gutter bar, a list
	// bullet, indentation. It is skipped by yank and search.
	Prefix []Span
	Spans  []Span
	// Wrapped says the row goes on with the text of the row above, which only
	// the width broke, and Gap is the space dropped at that break. Indent is
	// how many cells at the end of Prefix are the text's own indentation. A
	// yank puts them back.
	Wrapped bool
	Gap     string
	Indent  int
	// Msg marks the first line of a message, for ]m and [m.
	Msg bool
	// Head is the level of a document heading, for the outline rail.
	Head int
	// Src is the 1-based source line of a document line, 0 when none. Off
	// is the rune offset in it where an edited line's row starts.
	Src, Off int
	// Block is the index of the block the line came from, for folding.
	Block int
	// Dock pins this row above the prompt when the transcript is short.
	Dock bool
	// Fold says <CR> on this row opens or closes the block it heads.
	Fold bool
	// Item is what <CR> on this line opens: a workspace or session name.
	Item string
	// Widget is the plugin widget a row belongs to, kept when it wraps.
	Widget *protocol.Widget
	// Ranks are set only on statusline spans that may be dropped to fit.
	Ranks []int
	// Tint draws the line on the cursor line's color: a board row that has
	// just changed group settles with it.
	Tint bool
}

// Text is the line's content without its prefix.
func (l Line) Text() string {
	var b strings.Builder
	for _, s := range l.Spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

func (l Line) PrefixWidth() int {
	w := 0
	for _, s := range l.Prefix {
		w += Width(s.Text)
	}
	return w
}

func Width(s string) int { return uniseg.StringWidth(s) }

// RuneAt is the index in rs of the first rune of the character at screen
// column col. A wide character covers two columns.
func RuneAt(rs []rune, col int) int {
	g := uniseg.NewGraphemes(string(rs))
	i, c := 0, 0
	for g.Next() {
		if c += g.Width(); c > col {
			return i
		}
		i += len(g.Runes())
	}
	return len(rs)
}

// Truncate cuts s to at most n cells, marking the cut with an ellipsis.
func Truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if Width(s) <= n {
		return s
	}
	var b strings.Builder
	w := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		gw := g.Width()
		if w+gw > n-1 {
			break
		}
		b.WriteString(g.Str())
		w += gw
	}
	return b.String() + "…"
}

func Flatten(s string) string { return strings.Join(strings.Fields(s), " ") }

// plainTheme renders text whose styles are thrown away.
var plainTheme = &Theme{NoColor: true}

// Plain is markdown as one line of text, without its marks: a toast or a
// list row has no room for styles.
func Plain(s string) string {
	var parts []string
	for _, l := range RenderMarkdown(s, 1<<16, plainTheme, nil) {
		parts = append(parts, SpansText(l.Prefix)+l.Text())
	}
	return Flatten(strings.Join(parts, " "))
}

// token is a word, a run of spaces, or a line break. A word keeps its
// pieces apart because one word can carry several styles: markdown splits
// "report_progress" at the underscore, and the halves must not be broken
// across lines.
type token struct {
	pieces []Span
	space  bool
	br     bool
}

func (t token) width() int {
	n := 0
	for _, p := range t.pieces {
		n += Width(p.Text)
	}
	return n
}

func tokenize(spans []Span) []token {
	var out []token
	var word []Span
	flushWord := func() {
		if len(word) > 0 {
			out = append(out, token{pieces: word})
			word = nil
		}
	}
	for _, sp := range spans {
		var cur strings.Builder
		curSpace := false
		flush := func() {
			if cur.Len() == 0 {
				return
			}
			if curSpace {
				flushWord()
				out = append(out, token{pieces: []Span{{cur.String(), sp.Style}}, space: true})
			} else {
				word = append(word, Span{cur.String(), sp.Style})
			}
			cur.Reset()
		}
		for _, r := range sp.Text {
			if r == '\n' {
				flush()
				flushWord()
				out = append(out, token{br: true})
				continue
			}
			isSpace := r == ' ' || r == '\t'
			if cur.Len() > 0 && isSpace != curSpace {
				flush()
			}
			curSpace = isSpace
			if r == '\t' {
				r = ' '
			}
			cur.WriteRune(r)
		}
		flush()
	}
	flushWord()
	return out
}

// Wrap word-wraps spans to width. first prefixes the first line, rest every
// following line; both count against the width.
func Wrap(spans []Span, w int, first, rest []Span) []Line {
	if w < 8 {
		w = 8
	}
	pw := func(p []Span) int {
		n := 0
		for _, s := range p {
			n += Width(s.Text)
		}
		return n
	}
	var lines []Line
	cur := Line{Prefix: first}
	curW := pw(first)
	var pendingSpace Span
	hasPending := false
	newline := func(wrapped bool) {
		lines = append(lines, cur)
		cur = Line{Prefix: rest, Wrapped: wrapped}
		if wrapped && hasPending {
			cur.Gap = pendingSpace.Text
		}
		curW = pw(rest)
		hasPending = false
	}
	add := func(text string, st tcell.Style) {
		if n := len(cur.Spans); n > 0 && cur.Spans[n-1].Style == st {
			cur.Spans[n-1].Text += text
		} else {
			cur.Spans = append(cur.Spans, Span{text, st})
		}
		curW += Width(text)
	}
	for _, t := range tokenize(spans) {
		switch {
		case t.br:
			newline(false)
		case t.space:
			if len(cur.Spans) > 0 {
				pendingSpace, hasPending = t.pieces[0], true
			}
		default:
			tw := t.width()
			sw := 0
			if hasPending {
				sw = Width(pendingSpace.Text)
			}
			if len(cur.Spans) > 0 && curW+sw+tw > w {
				newline(true)
				sw = 0
			}
			if hasPending && sw > 0 {
				add(pendingSpace.Text, pendingSpace.Style)
			}
			hasPending = false
			if tw <= w-curW {
				for _, p := range t.pieces {
					add(p.Text, p.Style)
				}
				continue
			}
			// A word longer than a whole line is split where it overflows.
			for _, p := range t.pieces {
				text := p.Text
				for text != "" && Width(text) > w-curW {
					head, tail := splitAt(text, w-curW)
					if head == "" {
						if len(cur.Spans) > 0 {
							newline(true)
							continue
						}
						head, tail = firstGrapheme(text)
					}
					add(head, p.Style)
					text = tail
					newline(true)
				}
				if text != "" {
					add(text, p.Style)
				}
			}
		}
	}
	lines = append(lines, cur)
	return lines
}

// splitAt cuts s after at most n cells.
func splitAt(s string, n int) (string, string) {
	w, i := 0, 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if w+g.Width() > n {
			break
		}
		w += g.Width()
		_, i = g.Positions()
	}
	return s[:i], s[i:]
}

func firstGrapheme(s string) (string, string) {
	g := uniseg.NewGraphemes(s)
	if !g.Next() {
		return s, ""
	}
	_, end := g.Positions()
	return s[:end], s[end:]
}

// VimPattern turns a search in Vim's default (magic) syntax into a regexp:
// . * [ ] ^ $ keep their meaning, ( ) | + ? { } are plain text unless after
// a backslash, and \< \> are word edges. fold ignores case. A pattern that
// does not compile matches as plain text.
func VimPattern(q string, fold bool) *regexp.Regexp {
	var b strings.Builder
	if fold {
		b.WriteString("(?i)")
	}
	rs := []rune(q)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && i+1 < len(rs):
			i++
			switch c := rs[i]; c {
			case '(', ')', '|', '+', '?', '{', '}':
				b.WriteRune(c)
			case '=':
				b.WriteRune('?')
			case '<', '>':
				b.WriteString(`\b`)
			case 'd', 'D', 's', 'S', 'w', 'W':
				b.WriteRune('\\')
				b.WriteRune(c)
			default:
				b.WriteString(regexp.QuoteMeta(string(c)))
			}
		case strings.ContainsRune("()|+?{}", r):
			b.WriteString(regexp.QuoteMeta(string(r)))
		default:
			b.WriteRune(r)
		}
	}
	re, err := regexp.Compile(b.String())
	if err != nil {
		prefix := ""
		if fold {
			prefix = "(?i)"
		}
		re = regexp.MustCompile(prefix + regexp.QuoteMeta(q))
	}
	return re
}
