package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agentproc"
)

// A conn is one `opencode acp` process. ACP is JSON-RPC 2.0, a message per
// line: we send requests and the agent answers; the agent sends
// notifications (session/update) and requests of its own
// (session/request_permission) that we answer.

// idleFor is how long a process waits for its conversation's next turn
// before it ends.
var idleFor = 5 * time.Minute

// interruptWait is how long a stopped turn waits for opencode to end it
// before the process is killed.
var interruptWait = 3 * time.Second

// startWait bounds the requests that open a session. A wrapper can take a
// while to start the CLI.
var startWait = 30 * time.Second

var errExited = errors.New("opencode exited")

type conn struct {
	*agentproc.Proc
	next int
	// session is the ACP session open in this process, and model and
	// effort what it runs.
	session, model, effort string
	// work is the background shells and subagents not known to have ended, by
	// id, with when each started.
	work map[string]time.Time
}

// Busy keeps an idle process up: ending it would end its background work too.
func (c *conn) Busy() bool { return len(c.work) > 0 }

// message is any JSON-RPC message. A response has an ID and no Method; a
// request from the agent has both; a notification has only a Method.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

// start starts a process. Its lines wait in a buffer, so lines written
// between turns do not hold up the reader; the next turn drops them.
func start(cmd *exec.Cmd, key string) (*conn, error) {
	p, err := agentproc.Start(cmd, key, 256)
	if err != nil {
		return nil, err
	}
	return &conn{Proc: p, work: map[string]time.Time{}}, nil
}

// request sends a request and returns its id.
func (c *conn) request(method string, params any) int {
	c.next++
	// A failed write means the process is gone; the read sees it.
	_ = c.Send(map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params})
	return c.next
}

func (c *conn) notify(method string, params any) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (c *conn) reply(id json.RawMessage, result any) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *conn) fail(id json.RawMessage, code int, msg string) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}

// isResponse reports whether m answers the request id.
func (m message) isResponse(id int) bool {
	return m.Method == "" && string(m.ID) == fmt.Sprint(id)
}

// call sends a request and waits for its answer. Notifications on the way
// go to note; requests from the agent are refused, as none come before a
// prompt.
func (c *conn) call(ctx context.Context, method string, params any, note func(message)) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	id := c.request(method, params)
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%s: %w", method, ctx.Err())
		case line, open := <-c.Lines():
			if !open {
				return nil, errExited
			}
			var m message
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			switch {
			case m.isResponse(id):
				if m.Error != nil {
					return nil, m.Error
				}
				return m.Result, nil
			case m.Method != "" && len(m.ID) > 0:
				_ = c.fail(m.ID, -32601, "not expected now")
			case m.Method != "" && note != nil:
				note(m)
			}
		}
	}
}
