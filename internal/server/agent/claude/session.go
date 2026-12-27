package claude

import (
	"os/exec"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/agentproc"
)

// A turn of `claude -p` pays for starting Node, the hooks and the MCP servers
// before the model sees anything. A session keeps one process for a
// conversation, with --input-format stream-json: each turn is a line on its
// stdin, and ends with the `result` record on its stdout.

// idleFor is how long a session waits for its next turn before it ends. Each
// process holds a few hundred MB.
var idleFor = 5 * time.Minute

// interruptWait is how long a stopped turn waits for claude to end it before
// the process is killed.
var interruptWait = 3 * time.Second

type session struct {
	*agentproc.Proc
	// cost is what claude reported so far: it counts from the process start.
	cost float64
	// background is how many background tasks claude ran when its last
	// turn ended.
	background int
	// subagents are those the conversation started that have not ended.
	subagents *book
}

// Busy keeps an idle session up: ending the process would end its
// background work too.
func (s *session) Busy() bool { return s.background > 0 }

func (s *session) subagentBook() *book {
	if s.subagents == nil {
		s.subagents = &book{}
	}
	return s.subagents
}

// start starts a session. Its lines wait unbuffered: what claude writes
// between turns, such as the end of background work, is the next turn's.
func start(cmd *exec.Cmd, key string) (*session, error) {
	p, err := agentproc.Start(cmd, key, 0)
	if err != nil {
		return nil, err
	}
	return &session{Proc: p}, nil
}

func (s *session) prompt(text string, images []agent.Image) error {
	var content any = text
	if len(images) > 0 {
		// Images first: the model reads a picture better before the words
		// about it.
		blocks := []map[string]any{}
		for _, im := range images {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": im.Type, "data": im.Data,
			}})
		}
		content = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return s.Send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}})
}

func (s *session) interrupt() error {
	return s.Send(map[string]any{"type": "control_request", "request_id": "stop", "request": map[string]any{"subtype": "interrupt"}})
}
