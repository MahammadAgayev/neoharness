// Package md reads the two markdown lines that the server and the TUI must
// agree on: headings and the fences of code blocks, as CommonMark defines
// them. Inside a code block a "#" line is code, not a heading.
package md

import "strings"

// indent is the leading spaces of line, if there are at most 3: more make
// an indented code line, which is neither a heading nor a fence.
func indent(line string) (string, bool) {
	t := strings.TrimLeft(line, " ")
	return t, len(line)-len(t) <= 3
}

// Heading is the level and text of an ATX heading line ("## Text"), or 0
// when line is not one. The text has no closing "#"s.
func Heading(line string) (level int, text string) {
	t, ok := indent(line)
	if !ok {
		return 0, ""
	}
	n := len(t) - len(strings.TrimLeft(t, "#"))
	if n < 1 || n > 6 || len(t) > n && t[n] != ' ' && t[n] != '\t' {
		return 0, ""
	}
	text = strings.TrimSpace(strings.TrimRight(t[n:], " \t\r\n"))
	if closed := strings.TrimRight(text, "#"); closed == "" {
		text = ""
	} else if c := closed[len(closed)-1]; c == ' ' || c == '\t' {
		text = strings.TrimSpace(closed)
	}
	return n, text
}

// Opens says line opens a code block, and gives its fence mark, such as
// "```" or "~~~~", and its info string, such as "go".
func Opens(line string) (mark, info string, ok bool) {
	t, ok := indent(line)
	if !ok || len(t) < 3 || t[0] != '`' && t[0] != '~' {
		return "", "", false
	}
	n := len(t) - len(strings.TrimLeft(t, t[:1]))
	if n < 3 {
		return "", "", false
	}
	info = strings.TrimSpace(t[n:])
	if t[0] == '`' && strings.Contains(info, "`") {
		return "", "", false
	}
	return t[:n], info, true
}

// Closes says line closes a code block opened with mark: the same character,
// at least as many, and nothing after.
func Closes(line, mark string) bool {
	t, ok := indent(line)
	if !ok || mark == "" {
		return false
	}
	n := len(t) - len(strings.TrimLeft(t, mark[:1]))
	return n >= len(mark) && strings.TrimSpace(t[n:]) == ""
}

// Fence follows the code blocks of a text, a line at a time.
type Fence struct {
	mark string
}

// Next reads the next line and reports whether it is code: a fence line, or
// a line inside a block.
func (f *Fence) Next(line string) bool {
	if f.mark != "" {
		if Closes(line, f.mark) {
			f.mark = ""
		}
		return true
	}
	if mark, _, ok := Opens(line); ok {
		f.mark = mark
		return true
	}
	return false
}

// Open says the lines read so far left a code block open.
func (f *Fence) Open() bool { return f.mark != "" }
