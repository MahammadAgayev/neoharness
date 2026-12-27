// Package agentproc runs an agent's CLI as one process that outlives a turn
// and speaks a JSON message per line on its stdin and stdout. A Pool keeps
// the idle processes, one per conversation, for the next turn.
package agentproc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/procgroup"
)

// MaxLine is the longest line read. Tool results and diffs carry whole
// files, so lines run well past bufio's 64 KB default.
const MaxLine = 16 << 20

// MaxStderr is how much of the end of stderr a turn reports.
const MaxStderr = 2000

// Proc is one running agent process.
type Proc struct {
	// Key is the start settings that a turn must match to use the process.
	Key string
	// Stderr keeps the end of what the process writes there.
	Stderr Tail
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	lines  chan []byte // closed when the process exited
	done   chan struct{}
	once   sync.Once
	wmu    sync.Mutex
}

// Start starts cmd in its own process group. No context ends it: the turn
// that started it interrupts it, and Kill ends it. buffer is how many lines
// wait for a reader before the process is held up.
func Start(cmd *exec.Cmd, key string, buffer int) (*Proc, error) {
	p := &Proc{Key: key, cmd: cmd, lines: make(chan []byte, buffer), done: make(chan struct{})}
	procgroup.Isolate(cmd)
	var err error
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if p.stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	cmd.Stderr = &p.Stderr
	// A child that outlives a wrapper can hold its stderr open.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go p.read()
	return p, nil
}

func (p *Proc) read() {
	scanner := bufio.NewScanner(p.stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), MaxLine)
	for scanner.Scan() {
		select {
		case p.lines <- append([]byte(nil), scanner.Bytes()...):
		case <-p.done:
			// Killed: no turn reads any more, but Wait must still run.
		}
	}
	if err := scanner.Err(); err != nil {
		// Nothing reads stdout now, so the process would block on its next
		// write and Wait would never return.
		if errors.Is(err, bufio.ErrTooLong) {
			_, _ = p.Stderr.Write([]byte("\nneoharness: the agent wrote a line longer than 16 MB\n"))
		}
		p.Kill()
	}
	_ = p.cmd.Wait()
	close(p.lines)
}

// Lines are the lines the process writes; the channel closes when it exits.
func (p *Proc) Lines() <-chan []byte { return p.lines }

// Send writes v as one JSON line. A failed write means the process is gone;
// Lines closes then.
func (p *Proc) Send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

// Drain drops the lines that wait. It reports false when the process has
// exited.
func (p *Proc) Drain() bool {
	for {
		select {
		case _, open := <-p.lines:
			if !open {
				return false
			}
		default:
			return true
		}
	}
}

// Kill ends the process now. Closing our ends of the pipes also ends a child
// the kill did not reach.
func (p *Proc) Kill() {
	p.once.Do(func() { close(p.done) })
	_ = procgroup.Kill(p.cmd)
	_ = p.stdin.Close()
	_ = p.stdout.Close()
}

// ExitCode is the process's exit code, or -1 while it runs.
func (p *Proc) ExitCode() int {
	if st := p.cmd.ProcessState; st != nil {
		return st.ExitCode()
	}
	return -1
}

// Process returns p; a type that embeds a Proc gets it, for a Pool.
func (p *Proc) Process() *Proc { return p }

// Busy reports work the process must stay up for while it is idle. A Proc
// alone has none; a type that embeds it can say otherwise.
func (p *Proc) Busy() bool { return false }

// Output runs a short command and returns its stdout. When ctx ends, the
// command's whole process group is killed, so a wrapper's child cannot hold
// the pipe open.
func Output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	procgroup.Isolate(cmd)
	cmd.WaitDelay = time.Second
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return []byte(out.String()), err
	case <-ctx.Done():
		_ = procgroup.Kill(cmd)
		<-done
		return nil, ctx.Err()
	}
}

// Tail keeps the end of what a process writes to stderr.
type Tail struct {
	mu sync.Mutex
	b  strings.Builder
}

func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.b.Len() > 64*1024 {
		rest := Trim(t.b.String(), MaxStderr)
		t.b.Reset()
		t.b.WriteString(rest)
	}
	return t.b.Write(p)
}

// Take returns what was written since the last Take.
func (t *Tail) Take() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.b.String()
	t.b.Reset()
	return s
}

// Trim keeps the last n bytes of s, without the space around it. An error is
// at the end of a stderr dump, not the start.
func Trim(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
