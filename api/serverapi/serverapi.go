// Package serverapi is the client side of the server's local API: HTTP over a unix
// socket, with server-sent events for live updates.
//
// The TUI talks to the server only through this package. It holds no server state of
// its own, so closing and reopening the TUI loses nothing.
package serverapi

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

	"github.com/MahammadAgayev/neoharness/api/model"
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

// LegacySocketPath is where the server of a neoharness from before the
// server had its name, the server, listens.
func LegacySocketPath() string { return filepath.Join(Home(), "hub.sock") }

// Find is a client of the running server. Each connection tries
// SocketPath, then LegacySocketPath, where an older server listens; so a
// client made before a restart that moves the server keeps working.
func Find() *Client {
	return &Client{socket: SocketPath, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, "unix", SocketPath())
			if err == nil {
				return conn, nil
			}
			if old, oerr := d.DialContext(ctx, "unix", LegacySocketPath()); oerr == nil {
				return old, nil
			}
			return nil, err
		},
	}}}
}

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
	// for reopen_compact compact, ask or off, or for auto_compact a percent.
	// Empty goes back to the
	// config's.
	Local struct {
		Option string `json:"option"`
		Agent  string `json:"agent"`
	}
	ArtifactText struct {
		Artifact model.Artifact `json:"artifact"`
		Text     string         `json:"text"`
	}
	ArtifactEdit struct {
		Text string `json:"text"`
		// Base and BaseText are the version the edit started from, for a
		// merge when the artifact moved on.
		Base     int    `json:"base"`
		BaseText string `json:"baseText"`
		// Force saves over a newer version.
		Force bool `json:"force,omitempty"`
	}
	Answer struct {
		ID       string         `json:"id,omitempty"`
		Decision model.Decision `json:"decision"`
		Message  string         `json:"message,omitempty"`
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
		// UI says a TUI calls, and takes a model.UIReply.
		UI   bool           `json:"ui,omitempty"`
		Args map[string]any `json:"args,omitempty"`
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
	socket func() string
}

// Socket is where the client finds its server.
func (c *Client) Socket() string {
	s := c.socket()
	if _, err := os.Stat(s); err != nil && s == SocketPath() {
		if _, err := os.Stat(LegacySocketPath()); err == nil {
			return LegacySocketPath()
		}
	}
	return s
}

// New returns a client for the server listening on socket.
func New(socket string) *Client {
	return &Client{socket: func() string { return socket }, http: &http.Client{Transport: &http.Transport{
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

// Cost is what a workspace cost, or every workspace for "".
func (c *Client) Cost(workspace string) (model.CostReport, error) {
	var out model.CostReport
	return out, c.do(RouteCost.Method, RouteCost.Path()+"?workspace="+url.QueryEscape(workspace), nil, &out)
}

func (c *Client) Reload() error {
	return c.do(RouteReload.Method, RouteReload.Path(), nil, nil)
}

// Plugins is what the loaded plugins add to a TUI.
func (c *Client) Plugins() (model.PluginUI, error) {
	var out model.PluginUI
	return out, c.do(RoutePlugins.Method, RoutePlugins.Path(), nil, &out)
}

// Actions lists what Do can run.
func (c *Client) Actions() ([]model.Action, error) {
	var out []model.Action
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

func (c *Client) Workspaces() ([]model.WorkspaceView, error) {
	var out []model.WorkspaceView
	return out, c.do(RouteWorkspaces.Method, RouteWorkspaces.Path(), nil, &out)
}

// OpenFolder is the project of a folder, which the server makes the first time.
func (c *Client) OpenFolder(dir string) (model.WorkspaceView, error) {
	var out model.WorkspaceView
	return out, c.do(RouteOpenFolder.Method, RouteOpenFolder.Path(), Folder{Dir: dir}, &out)
}

// OpenCoordinator gives a project its coordinator, made the first time.
func (c *Client) OpenCoordinator(workspace string) error {
	return c.do(RouteCoordinator.Method, RouteCoordinator.Path(workspace), nil, nil)
}

func (c *Client) SetLocal(name, option, value string) error {
	return c.do(RouteSetLocal.Method, RouteSetLocal.Path(name), Local{Option: option, Agent: value}, nil)
}

func (c *Client) Artifacts(workspace string) ([]model.Artifact, error) {
	var out []model.Artifact
	return out, c.do(RouteArtifacts.Method, RouteArtifacts.Path(workspace), nil, &out)
}

// Tool reads what one tool call of a session returned.
func (c *Client) Tool(workspace, session, id string) (model.ToolResult, error) {
	var out model.ToolResult
	err := c.do(RouteTool.Method, RouteTool.Path(workspace, session, id), nil, &out)
	return out, err
}

func (c *Client) Artifact(workspace, name string) (model.Artifact, string, error) {
	var out ArtifactText
	err := c.do(RouteArtifact.Method, RouteArtifact.Path(workspace, name), nil, &out)
	return out.Artifact, out.Text, err
}

func (c *Client) EditArtifact(workspace, name, text, baseText string, base int, force bool) (model.Artifact, string, error) {
	var out ArtifactText
	err := c.do(RouteEditArtifact.Method, RouteEditArtifact.Path(workspace, name), ArtifactEdit{Text: text, Base: base, BaseText: baseText, Force: force}, &out)
	return out.Artifact, out.Text, err
}

// MergeArtifact is the merge an edit from version base would get on save,
// without saving it.
func (c *Client) MergeArtifact(workspace, name, text, baseText string, base int) (model.Merge, error) {
	var m model.Merge
	err := c.do(RouteMergeArtifact.Method, RouteMergeArtifact.Path(workspace, name), ArtifactEdit{Text: text, Base: base, BaseText: baseText}, &m)
	return m, err
}

func (c *Client) Sessions(workspace string) ([]model.SessionView, error) {
	var out []model.SessionView
	return out, c.do(RouteSessions.Method, RouteSessions.Path(workspace), nil, &out)
}

func (c *Client) OpenSession(workspace, name, brief string) error {
	return c.do(RouteOpenSession.Method, RouteOpenSession.Path(workspace), NewSession{Name: name, Brief: brief}, nil)
}

func (c *Client) Events(workspace, session string, tail int) ([]model.Event, error) {
	var out []model.Event
	return out, c.do(RouteEvents.Method, fmt.Sprintf("%s?tail=%d", RouteEvents.Path(workspace, session), tail), nil, &out)
}

func (c *Client) Choices(workspace, session string) (model.Choices, error) {
	var out model.Choices
	return out, c.do(RouteChoices.Method, RouteChoices.Path(workspace, session), nil, &out)
}

func (c *Client) Completions(workspace, session, query string) (model.Completions, error) {
	var out model.Completions
	return out, c.do(RouteCompletions.Method, RouteCompletions.Path(workspace, session)+"?q="+url.QueryEscape(query), nil, &out)
}

func (c *Client) Send(workspace, session, text string, images ...[]byte) error {
	return c.do(RouteSend.Method, RouteSend.Path(workspace, session), Message{Text: text, Images: images}, nil)
}

func (c *Client) SendFromTerminal(workspace, session, text string, images ...[]byte) (model.TerminalCommand, error) {
	var command model.TerminalCommand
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

func (c *Client) Answer(workspace, session, id string, d model.Decision, msg string) error {
	return c.do(RouteAnswer.Method, RouteAnswer.Path(workspace, session), Answer{ID: id, Decision: d, Message: msg}, nil)
}

func (c *Client) Waits() ([]model.Wait, error) {
	var ws []model.Wait
	return ws, c.do(RouteWaits.Method, RouteWaits.Path(), nil, &ws)
}

// Dismiss takes a notice or a failure off the waits list.
func (c *Client) Dismiss(workspace, session, id string) error {
	return c.do(RouteDismiss.Method, RouteDismiss.Path(workspace, session, id), nil, nil)
}

// Updates streams server updates until ctx ends or the connection drops. The
// channel is closed when the stream ends; the caller reconnects and reloads.
func (c *Client) Updates(ctx context.Context) (<-chan model.Update, error) {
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
	ch := make(chan model.Update, 256)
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
			var u model.Update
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

func (c *Client) do(method, path string, body, out any) error {
	return c.doContext(context.Background(), method, path, body, out)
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
				return model.NotFound(e.Error)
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

// CodeNotFound is the Error code of a workspace, session or artifact that
// is not there.
const CodeNotFound = "not_found"

// ErrOldServer is a call the server does not know, as one of an older build.
var ErrOldServer = errors.New("the server is older and does not know this")
