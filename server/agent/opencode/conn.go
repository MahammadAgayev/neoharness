package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/server/procgroup"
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
	// key is the start settings that a turn must match to use the process.
	key    string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	lines  chan []byte // closed when the process exited
	done   chan struct{}
	once   sync.Once
	stderr tail
	wmu    sync.Mutex
	next   int
	// session is the ACP session open in this process, and model and
	// effort what it runs.
	session, model, effort string
	idle                   *time.Timer
}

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

// start starts a process. It outlives the turn that started it, so no
// context ends it: the turn cancels, and kill ends it.
func start(cmd *exec.Cmd, key string) (*conn, error) {
	// A buffer, so lines written between turns do not hold up the reader;
	// the next turn drops them.
	c := &conn{key: key, cmd: cmd, lines: make(chan []byte, 256), done: make(chan struct{})}
	procgroup.Isolate(cmd)
	var err error
	if c.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if c.stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	cmd.Stderr = &c.stderr
	// A child that outlives a wrapper can hold its stderr open.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		scanner := bufio.NewScanner(c.stdout)
		// Tool results and diffs carry whole files.
		scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			select {
			case c.lines <- append([]byte(nil), scanner.Bytes()...):
			case <-c.done:
				// Killed: no turn reads any more, but Wait must still run.
			}
		}
		_ = cmd.Wait()
		close(c.lines)
	}()
	return c, nil
}

func (c *conn) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

// request sends a request and returns its id.
func (c *conn) request(method string, params any) int {
	c.next++
	// A failed write means the process is gone; the read sees it.
	_ = c.send(map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params})
	return c.next
}

func (c *conn) notify(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (c *conn) reply(id json.RawMessage, result any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *conn) fail(id json.RawMessage, code int, msg string) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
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
		case line, open := <-c.lines:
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

// stale drops what the process wrote since the last turn. It reports false
// when the process has exited.
func (c *conn) stale() bool {
	for {
		select {
		case _, open := <-c.lines:
			if !open {
				return false
			}
		default:
			return true
		}
	}
}

// kill ends the process now. Closing our ends of the pipes also ends
// a child the kill did not reach.
func (c *conn) kill() {
	c.once.Do(func() { close(c.done) })
	_ = procgroup.Kill(c.cmd)
	_ = c.stdin.Close()
	_ = c.stdout.Close()
}

func (c *conn) exitCode() int {
	if st := c.cmd.ProcessState; st != nil {
		return st.ExitCode()
	}
	return -1
}

// pool keeps the idle processes, one per conversation. A process is out of
// the pool while a turn uses it.
type pool struct {
	mu     sync.Mutex
	conns  map[string]*conn
	closed bool
}

func newPool() *pool { return &pool{conns: map[string]*conn{}} }

// take returns the idle process of the conversation if it was started with
// key, and ends one that was not.
func (p *pool) take(conversation, key string) *conn {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.conns[conversation]
	if c == nil {
		return nil
	}
	delete(p.conns, conversation)
	c.idle.Stop()
	if c.key != key {
		c.kill()
		return nil
	}
	return c
}

// put keeps a process that ended a turn for the conversation's next one.
func (p *pool) put(conversation string, c *conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || conversation == "" || p.conns[conversation] != nil {
		c.kill()
		return
	}
	p.conns[conversation] = c
	c.idle = time.AfterFunc(idleFor, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.conns[conversation] == c {
			delete(p.conns, conversation)
			c.kill()
		}
	})
}

// close ends every idle process, and those that turns give back later.
func (p *pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for k, c := range p.conns {
		c.idle.Stop()
		c.kill()
		delete(p.conns, k)
	}
}

const maxStderr = 2000

// tail keeps the end of what a process writes to stderr.
type tail struct {
	mu sync.Mutex
	b  strings.Builder
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.b.Len() > 64*1024 {
		rest := trim(t.b.String(), maxStderr)
		t.b.Reset()
		t.b.WriteString(rest)
	}
	return t.b.Write(p)
}

// take returns what was written since the last take.
func (t *tail) take() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.b.String()
	t.b.Reset()
	return s
}

func trim(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
