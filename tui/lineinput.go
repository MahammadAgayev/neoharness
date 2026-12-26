package tui

import "unicode"

// lineInput is one line the person types, with a cursor: the : line and a
// picker's query. Its keys are those of Vim's command line.
type lineInput struct {
	text []rune
	cur  int
}

// key edits the line by one key. It reports false for a key it does not
// know, which the caller may use.
func (l *lineInput) key(k string, r rune, isRune bool) bool {
	switch k {
	case "<BS>":
		if l.cur > 0 {
			l.text = append(l.text[:l.cur-1], l.text[l.cur:]...)
			l.cur--
		}
	case "<Del>":
		if l.cur < len(l.text) {
			l.text = append(l.text[:l.cur], l.text[l.cur+1:]...)
		}
	case "<Left>":
		l.cur = max(l.cur-1, 0)
	case "<Right>":
		l.cur = min(l.cur+1, len(l.text))
	case "<Home>", "<C-b>":
		l.cur = 0
	case "<End>", "<C-e>":
		l.cur = len(l.text)
	case "<C-u>":
		l.text, l.cur = append([]rune{}, l.text[l.cur:]...), 0
	case "<C-w>":
		i := wordStart(l.text, l.cur)
		l.text, l.cur = append(l.text[:i], l.text[l.cur:]...), i
	case "<Space>":
		l.insert(' ')
	default:
		if !isRune {
			return false
		}
		l.insert(r)
	}
	return true
}

func (l *lineInput) insert(r rune) {
	l.text = append(l.text[:l.cur], append([]rune{r}, l.text[l.cur:]...)...)
	l.cur++
}

func (l *lineInput) set(s string) { l.text, l.cur = []rune(s), len([]rune(s)) }

// wordStart is where <C-w> deletes back to from cur: over the spaces before
// it, then over the word.
func wordStart(text []rune, cur int) int {
	i := cur
	for i > 0 && unicode.IsSpace(text[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(text[i-1]) {
		i--
	}
	return i
}

// lineStart is where <C-u> deletes back to from cur in a text of several
// lines: the start of the line, or, at the start, the line above's end.
func lineStart(text []rune, cur int) int {
	i := cur
	for i > 0 && text[i-1] != '\n' {
		i--
	}
	if i == cur && i > 0 {
		i--
	}
	return i
}
