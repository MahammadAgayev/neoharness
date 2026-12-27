package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/workspace"
)

type session struct {
	askCancel          context.CancelFunc
	pluginConversation string
	t                  *workspace.Session
	started            bool // the current turn produced output, so its session exists
	run                *turnRun
	background         int
	// subagents are the subagents that run now, by the tool call that
	// started them.
	subagents map[string]bool
	// subNames are the subagents' names, and subCalls the subagent of each
	// of their tool calls, so a permission names who asks.
	subNames map[string]string
	subCalls map[string]string
	// interrupted marks a turn that SendNow or Stop stopped; dropped says
	// Stop did, so the messages of the turn do not go again.
	interrupted, dropped bool
	// wake is the timer of the session's wake-up.
	wake  *time.Timer
	perms []*pending
	state protocol.State
	// deleted stops a turn that is still unwinding from writing the session
	// back to disk.
	deleted bool
	branch  string
	// autoTried stops a summary that fails from being asked for again
	// before every turn of the same session.
	autoTried bool
	widgets   []protocol.Widget
	// f is what the journal says of the session now.
	f facts
	// stream is the reply so far, which streamTimer sends; streamed says
	// clients show some of it.
	stream      string
	streamTimer *time.Timer
	streamed    bool
}

func (th *session) resolve() bool {
	if th.t.Resolved {
		return false
	}
	th.t.Resolved = true
	th.t.Queue = []workspace.Message{}
	th.t.WakeAt, th.t.WakeNote = time.Time{}, ""
	return true
}

func (th *session) reopen() bool {
	if !th.t.Resolved {
		return false
	}
	th.t.Resolved = false
	th.t.AgentTurns = 0
	return true
}

// acceptMessage reports whether accepting the sender reopened the session.
func (th *session) acceptMessage(from string) (reopened bool, err error) {
	name := th.t.Name
	if from == name {
		return false, errors.New("a session cannot message itself")
	}
	if host := th.t.Location.Host; host != "" {
		return false, fmt.Errorf("%s ran on %s over ssh; neoharness runs sessions on this machine only, so open a new one", name, host)
	}
	if from == protocol.User {
		return th.reopen(), nil
	}
	if th.t.Resolved {
		return false, fmt.Errorf("session %q is resolved; only the person can reopen it", name)
	}
	return false, nil
}
