package tui

import "testing"

// Names and abbreviations are unique, so a name runs one command only.
func TestCommandNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range exCmds() {
		for _, n := range append(append([]string{}, c.Names...), c.Abbrev...) {
			if seen[n] {
				t.Errorf(":%s names two commands", n)
			}
			seen[n] = true
		}
	}
}
