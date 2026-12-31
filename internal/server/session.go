package server

import (
	"context"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

type session struct {
	askCancel          context.CancelFunc
	pluginConversation string
	t                  *entities.Session
	started            bool // the current turn produced output, so its session exists
	run                *turnRun
	// agent ran the last turn; the work it left in the background is its.
	agent      agent.Agent
	background int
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
