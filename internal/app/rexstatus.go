package app

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/MahammadAgayev/neoharness/internal/shared/oneline"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// The sessions run under the server, so the TUI reports their state to Rex
// with OSC 7501. A tab out of focus can show work, waits or unread results.

// rexState is what the Rex tab was told. out writes to the terminal, nil
// outside Rex, and sent is the last report. done counts the unread completions
// in this workspace, and doneSession is the newest one's session.
type rexState struct {
	out         func([]byte)
	sent        string
	done        int
	doneSession string
}

// inRex says the TUI runs in a Rex tab.
func inRex() bool { return os.Getenv("TERM_PROGRAM") == "rex" }

// rexStatus gives waits and running turns priority over unread completions.
func (a *App) rexStatus() string {
	state, kind, msg := "idle", "", ""
	permits, fails := 0, 0
	first := ""
	for _, w := range a.srv.waits {
		if w.Kind == protocol.WaitPermission {
			permits++
		} else {
			fails++
		}
		if first == "" {
			first = w.Session + ": " + w.Text
		}
	}
	running := 0
	for _, v := range a.srv.sessions {
		if v.State == protocol.StateRunning {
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
	case a.rex.done > 0:
		state, msg = "done", a.rexCompletion()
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
		msg = styled.Flatten(strings.Map(noControl, msg))
		s += ":msg=" + base64.StdEncoding.EncodeToString([]byte(styled.Truncate(msg, 120)))
	}
	return "\x1b]7501;" + s + "\x1b\\"
}

func (a *App) rexCompletion() string {
	name := a.rex.doneSession
	if a.rex.done > 1 {
		return fmt.Sprintf("%d turns finished · latest: %s", a.rex.done, name)
	}
	reply := oneline.First(a.srv.sessions[name].Reply)
	if reply == "" || strings.EqualFold(strings.TrimSuffix(reply, "."), "done") {
		return name + " finished"
	}
	return name + ": " + reply
}

// sendRexStatus writes the report when it changes.
func (a *App) sendRexStatus() {
	if a.rex.out == nil {
		return
	}
	if r := a.rexStatus(); r != a.rex.sent {
		a.rex.sent = r
		a.rex.out([]byte(r))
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
