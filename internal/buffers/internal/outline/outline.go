// Package outline finds Markdown headings and code fences for the file editor.
package outline

import "strings"

// indent is the leading spaces of line, if there are at most 3: more make
// an indented code line, which is neither a heading nor a fence.
func indent(line string) (string, bool) {
	t := strings.TrimLeft(line, " ")
	return t, len(line)-len(t) <= 3
}

// HeadingLevel returns the level of a heading such as "## Text", or 0.
func HeadingLevel(line string) int {
	t, ok := indent(line)
	if !ok {
		return 0
	}
	n := len(t) - len(strings.TrimLeft(t, "#"))
	if n < 1 || n > 6 || len(t) > n && t[n] != ' ' && t[n] != '\t' {
		return 0
	}
	return n
}

func fenceStart(line string) string {
	t, ok := indent(line)
	if !ok || len(t) < 3 || t[0] != '`' && t[0] != '~' {
		return ""
	}
	n := len(t) - len(strings.TrimLeft(t, t[:1]))
	if n < 3 || t[0] == '`' && strings.Contains(t[n:], "`") {
		return ""
	}
	return t[:n]
}

// A closing fence uses the same character, at least as many times.
func fenceEnd(line, mark string) bool {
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

// Next reports whether the line is in a code block and whether it is the
// opening or closing fence.
func (f *Fence) Next(line string) (code, fence bool) {
	if f.mark != "" {
		if fenceEnd(line, f.mark) {
			f.mark = ""
			return true, true
		}
		return true, false
	}
	f.mark = fenceStart(line)
	opens := f.mark != ""
	return opens, opens
}
