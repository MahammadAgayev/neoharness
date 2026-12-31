package app

import (
	"regexp"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// Every `:` command is in :help, so a command added to the table and not to
// the help fails here.
func TestEveryCommandIsInHelp(t *testing.T) {
	h := start(t)
	var text strings.Builder
	for _, row := range h.a.helpBuf().Content.(*buffers.Help).Rows {
		text.WriteString(" " + row.Key + " ")
	}
	for _, c := range exCmds() {
		name := c.Names[0]
		if !regexp.MustCompile(`:` + regexp.QuoteMeta(name) + `\b`).MatchString(text.String()) {
			t.Errorf(":%s is not in :help", name)
		}
	}
}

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
