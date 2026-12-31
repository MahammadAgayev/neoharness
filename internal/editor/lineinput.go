package editor

import "unicode"

// LineInput is one line the person types, with a cursor: the : line and a
// picker's query. Its keys are those of Vim's command line.
type LineInput struct {
	Text []rune
	Cur  int
}

// Key edits the line by one key. It reports false for a key it does not
// know, which the caller may use.
func (l *LineInput) Key(k string, r rune, isRune bool) bool {
	switch k {
	case "<BS>":
		if l.Cur > 0 {
			l.Text = append(l.Text[:l.Cur-1], l.Text[l.Cur:]...)
			l.Cur--
		}
	case "<Del>":
		if l.Cur < len(l.Text) {
			l.Text = append(l.Text[:l.Cur], l.Text[l.Cur+1:]...)
		}
	case "<Left>":
		l.Cur = max(l.Cur-1, 0)
	case "<Right>":
		l.Cur = min(l.Cur+1, len(l.Text))
	case "<Home>", "<C-b>":
		l.Cur = 0
	case "<End>", "<C-e>":
		l.Cur = len(l.Text)
	case "<C-u>":
		l.Text, l.Cur = append([]rune{}, l.Text[l.Cur:]...), 0
	case "<C-w>":
		i := wordStart(l.Text, l.Cur)
		l.Text, l.Cur = append(l.Text[:i], l.Text[l.Cur:]...), i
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

func (l *LineInput) insert(r rune) {
	l.Text = append(l.Text[:l.Cur], append([]rune{r}, l.Text[l.Cur:]...)...)
	l.Cur++
}

func (l *LineInput) Set(s string) { l.Text, l.Cur = []rune(s), len([]rune(s)) }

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
