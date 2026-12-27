// Package oneline makes one line of a text, for a row, a status or a log.
package oneline

import "strings"

// First is the first line of s, without the space around s.
func First(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// Cut puts s on one line and cuts it to n runes, marking the cut with an
// ellipsis.
func Cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
