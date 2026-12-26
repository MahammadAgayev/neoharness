package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// In a Rex tab the TUI tells Rex what this project needs, through Rex's
// program status escape code (OSC 7501), so a tab out of focus shows a
// spinner or a waiting mark. The sessions run under the server, so no agent
// writes this; the TUI does, from the same counts as the command line.

// inRex says the TUI runs in a Rex tab.
func inRex() bool { return os.Getenv("TERM_PROGRAM") == "rex" }

// rexStatus is the report for the project: blocked while a permission waits,
// error while only a failure does, working while a session runs, else idle.
func (a *App) rexStatus() string {
	state, kind, msg := "idle", "", ""
	permits, fails := 0, 0
	first := ""
	for _, w := range a.waits {
		if w.Kind == model.WaitPermission {
			permits++
		} else {
			fails++
		}
		if first == "" {
			first = w.Session + ": " + flatten(strings.Map(noControl, w.Text))
		}
	}
	running := 0
	for _, v := range a.sessions {
		if v.State == model.StateRunning {
			running++
		}
	}
	switch {
	case permits > 0:
		state, kind = "blocked", "permission"
	case fails > 0:
		state = "error"
	case running > 0:
		state = "working"
	}
	if n := permits + fails; n > 1 {
		msg = fmt.Sprintf("%d wait: %s", n, first)
	} else if n == 1 {
		msg = first
	}
	s := "state=" + state
	if kind != "" {
		s += ":kind=" + kind
	}
	s += ":app=neoharness"
	if msg != "" {
		s += ":msg=" + base64.StdEncoding.EncodeToString([]byte(truncate(msg, 120)))
	}
	return "\x1b]7501;" + s + "\x1b\\"
}

// sendRexStatus writes the report when it changes.
func (a *App) sendRexStatus() {
	if a.rexOut == nil {
		return
	}
	if r := a.rexStatus(); r != a.rexSent {
		a.rexSent = r
		a.rexOut([]byte(r))
	}
}

// noControl turns a control character into a space: Rex drops a whole report
// whose message holds a newline, and a stray ESC would end the code early.
func noControl(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}
