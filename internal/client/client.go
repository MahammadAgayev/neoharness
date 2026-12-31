// Package client calls the server's local API: HTTP over a unix socket, with
// server-sent events for live updates. It also holds the request paths, which
// the server uses too.
//
// The TUI talks to the server only through this package. It holds no server state of
// its own, so closing and reopening the TUI loses nothing.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Home is neoharness's folder: NEOHARNESS_HOME, so tests and alternate
// homes get their own server, else ~/.neoharness.
func Home() string {
	if h := os.Getenv("NEOHARNESS_HOME"); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".neoharness"
	}
	return filepath.Join(home, ".neoharness")
}

// SocketPath is where the server listens.
func SocketPath() string { return filepath.Join(Home(), "server.sock") }

// Find returns a client for the server in the current home.
func Find() *Client { return New(SocketPath()) }

// Request bodies, shared with the server.
type (
	NewSession struct {
		Name  string `json:"name"`
		Brief string `json:"brief,omitempty"`
	}
	Message struct {
		Text string `json:"text"`
		// Images go with the text, which names them `[image 1]` and so on.
		Images [][]byte `json:"images,omitempty"`
		// Now stops the running turn so the message goes at once.
		Now bool `json:"now,omitempty"`
		// Terminal lets the client run a command that needs the agent's own UI.
		Terminal bool `json:"terminal,omitempty"`
	}
	Folder struct {
		Dir string `json:"dir"`
	}
	// Local is a :setlocal. Agent is the option's value: an agent's name,
	// for auto_compact a percent, or for textwidth a number.
	// Empty goes back to the config's.
	Local struct {
		Option string `json:"option"`
		Agent  string `json:"agent"`
	}
	Answer struct {
		ID       string            `json:"id,omitempty"`
		Decision protocol.Decision `json:"decision"`
		Message  string            `json:"message,omitempty"`
	}
	// Call runs an action: a built-in one or one init.lua made. Project and
	// Session are where it runs from; actions take them when an argument
	// leaves them out.
	Call struct {
		Name    string `json:"name"`
		Project string `json:"project,omitempty"`
		Session string `json:"session,omitempty"`
		// Kind is "builtin" or "lua" for one of only those, "event" for
		// ui.back, or "answer" for a UIPrompt, whose token is Name.
		Kind string `json:"kind,omitempty"`
		// UI says a TUI calls, and takes a protocol.UIReply.
		UI        bool           `json:"ui,omitempty"`
		Args      map[string]any `json:"args,omitempty"`
		UIOptions map[string]any `json:"uiOptions,omitempty"`
	}
	// Error is a failed call. Code says what kind of failure it is when a
	// client may act on it: CodeNotFound, or empty for a bad request.
	Error struct {
		Error string `json:"error"`
		Code  string `json:"code,omitempty"`
	}
	// Info is the server process itself. Version is empty for a build without
	// version control data.
	Info struct {
		Version string    `json:"version,omitempty"`
		PID     int       `json:"pid"`
		Started time.Time `json:"started"`
	}
)

// Client talks to a server.
type Client struct {
	http   *http.Client
	socket string
}

// Socket is where the client finds its server.
func (c *Client) Socket() string { return c.socket }

// New returns a client for the server listening on socket.
func New(socket string) *Client {
	return &Client{socket: socket, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}}
}

// Ping reports whether a server answers. It lists the workspaces, which
// every server version serves.
func (c *Client) Ping() error {
	_, err := c.Workspaces()
	return err
}

func (c *Client) Info() (Info, error) {
	var out Info
	return out, c.do(RouteInfo.Method, RouteInfo.Path(), nil, &out)
}

// StopServer asks the server to stop its turns and exit. It returns before the server
// is gone.
func (c *Client) StopServer() error {
	return c.do(RouteStopServer.Method, RouteStopServer.Path(), nil, nil)
}

func (c *Client) Reload() error {
	return c.doContext(context.Background(), RouteReload.Method, RouteReload.Path(), nil, nil)
}

// Plugins is what the loaded plugins add to a TUI.
func (c *Client) Plugins() (protocol.PluginUI, error) {
	var out protocol.PluginUI
	return out, c.do(RoutePlugins.Method, RoutePlugins.Path(), nil, &out)
}

// Actions lists what Do can run.
func (c *Client) Actions() ([]protocol.Action, error) {
	var out []protocol.Action
	return out, c.do(RouteActions.Method, RouteActions.Path(), nil, &out)
}

// Do runs an action in the server and returns its result as JSON.
func (c *Client) Do(call Call) (json.RawMessage, error) {
	return c.DoContext(context.Background(), call)
}

func (c *Client) DoContext(ctx context.Context, call Call) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.doContext(ctx, RouteDo.Method, RouteDo.Path(), call, &out)
}

func (c *Client) Workspaces() ([]protocol.WorkspaceView, error) {
	var out []protocol.WorkspaceView
	return out, c.do(RouteWorkspaces.Method, RouteWorkspaces.Path(), nil, &out)
}

// OpenFolder is the project of a folder, which the server makes the first time.
func (c *Client) OpenFolder(dir string) (protocol.WorkspaceView, error) {
	var out protocol.WorkspaceView
	return out, c.do(RouteOpenFolder.Method, RouteOpenFolder.Path(), Folder{Dir: dir}, &out)
}

func (c *Client) SetLocal(name, option, value string) error {
	return c.do(RouteSetLocal.Method, RouteSetLocal.Path(name), Local{Option: option, Agent: value}, nil)
}

// Tool reads what one tool call of a session returned.
func (c *Client) Tool(workspace, session, id string) (protocol.ToolResult, error) {
	var out protocol.ToolResult
	err := c.do(RouteTool.Method, RouteTool.Path(workspace, session, id), nil, &out)
	return out, err
}

func (c *Client) Sessions(workspace string) ([]protocol.SessionView, error) {
	var out []protocol.SessionView
	return out, c.do(RouteSessions.Method, RouteSessions.Path(workspace), nil, &out)
}

func (c *Client) OpenSession(workspace, name, brief string) error {
	return c.do(RouteOpenSession.Method, RouteOpenSession.Path(workspace), NewSession{Name: name, Brief: brief}, nil)
}

func (c *Client) Events(workspace, session string, tail int) ([]protocol.Event, error) {
	var out []protocol.Event
	return out, c.doContext(context.Background(), RouteEvents.Method, fmt.Sprintf("%s?tail=%d", RouteEvents.Path(workspace, session), tail), nil, &out)
}

func (c *Client) Choices(workspace, session string) (protocol.Choices, error) {
	var out protocol.Choices
	return out, c.doContext(context.Background(), RouteChoices.Method, RouteChoices.Path(workspace, session), nil, &out)
}

func (c *Client) Completions(workspace, session, query string) (protocol.Completions, error) {
	var out protocol.Completions
	return out, c.doContext(context.Background(), RouteCompletions.Method, RouteCompletions.Path(workspace, session)+"?q="+url.QueryEscape(query), nil, &out)
}

func (c *Client) Send(workspace, session, text string, images ...[]byte) error {
	return c.do(RouteSend.Method, RouteSend.Path(workspace, session), Message{Text: text, Images: images}, nil)
}

func (c *Client) SendFromTerminal(workspace, session, text string, images ...[]byte) (protocol.TerminalCommand, error) {
	var command protocol.TerminalCommand
	err := c.do(RouteSend.Method, RouteSend.Path(workspace, session), Message{Text: text, Images: images, Terminal: true}, &command)
	return command, err
}

func (c *Client) SendNow(workspace, session, text string, images ...[]byte) error {
	return c.do(RouteSend.Method, RouteSend.Path(workspace, session), Message{Text: text, Images: images, Now: true}, nil)
}

func (c *Client) Stop(workspace, session string) error {
	return c.do(RouteStop.Method, RouteStop.Path(workspace, session), nil, nil)
}

// TakeBack stops the running turn and takes the person's message in it off
// the transcript.
func (c *Client) TakeBack(workspace, session string) error {
	return c.do(RouteTakeBack.Method, RouteTakeBack.Path(workspace, session), nil, nil)
}

// Unqueue takes back a queued message; at is when it was queued.
func (c *Client) Unqueue(workspace, session string, at time.Time) error {
	return c.do(RouteUnqueue.Method, RouteUnqueue.Path(workspace, session)+"?at="+url.QueryEscape(at.Format(time.RFC3339Nano)), nil, nil)
}

func (c *Client) Resolve(workspace, session string) error {
	return c.do(RouteResolve.Method, RouteResolve.Path(workspace, session), nil, nil)
}

func (c *Client) Delete(workspace, session string) error {
	return c.do(RouteDelete.Method, RouteDelete.Path(workspace, session), nil, nil)
}

func (c *Client) Reopen(workspace, session string) error {
	return c.do(RouteReopen.Method, RouteReopen.Path(workspace, session), nil, nil)
}

func (c *Client) Answer(workspace, session, id string, d protocol.Decision, msg string) error {
	return c.do(RouteAnswer.Method, RouteAnswer.Path(workspace, session), Answer{ID: id, Decision: d, Message: msg}, nil)
}

func (c *Client) Waits() ([]protocol.Wait, error) {
	var ws []protocol.Wait
	return ws, c.do(RouteWaits.Method, RouteWaits.Path(), nil, &ws)
}

// Dismiss takes a notice or a failure off the waits list.
func (c *Client) Dismiss(workspace, session, id string) error {
	return c.do(RouteDismiss.Method, RouteDismiss.Path(workspace, session, id), nil, nil)
}

// Updates streams server updates until ctx ends or the connection drops. The
// channel is closed when the stream ends; the caller reconnects and reloads.
func (c *Client) Updates(ctx context.Context) (<-chan protocol.Update, error) {
	req, err := http.NewRequestWithContext(ctx, RouteUpdates.Method, "http://server"+RouteUpdates.Path(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("updates: %s", resp.Status)
	}
	ch := make(chan protocol.Update, 256)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
		for sc.Scan() {
			line, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var u protocol.Update
			if json.Unmarshal([]byte(line), &u) != nil {
				continue
			}
			select {
			case ch <- u:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// answerIn is how long a call waits for the server. The TUI makes these calls
// between two keys, so a server that hangs must not hold it for good. Calls
// that can take long, such as Do and Completions, do not use it.
var answerIn = 10 * time.Second

func (c *Client) do(method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), answerIn)
	defer cancel()
	err := c.doContext(ctx, method, path, body, out)
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("the server did not answer in %s; it may still do it", answerIn)
	}
	return err
}

func (c *Client) doContext(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://server"+path, rd)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e Error
		if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error != "" {
			if e.Code == CodeNotFound {
				return protocol.NotFound(e.Error)
			}
			return errors.New(e.Error)
		}
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%s %s: %w", method, path, ErrOldServer)
		}
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// CodeNotFound is the Error code of a workspace or session that
// is not there.
const CodeNotFound = "not_found"

// ErrOldServer is a call the server does not know, as one of an older build.
var ErrOldServer = errors.New("the server is older and does not know this")
