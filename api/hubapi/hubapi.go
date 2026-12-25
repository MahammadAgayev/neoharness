// Package hubapi is the client side of the hub's local API: HTTP over a unix
// socket, with server-sent events for live updates.
//
// The TUI talks to the hub only through this package. It holds no hub state of
// its own, so closing and reopening the TUI loses nothing.
package hubapi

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

// SocketPath is where the hub listens. It follows NEOHARNESS_HOME so tests and
// alternate homes get their own hub.
func SocketPath() string {
	if h := os.Getenv("NEOHARNESS_HOME"); h != "" {
		return filepath.Join(h, "hub.sock")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".neoharness", "hub.sock")
	}
	return filepath.Join(home, ".neoharness", "hub.sock")
}

// Request bodies, shared with the server.
type (
	NewWorkspace struct {
		Name string `json:"name"`
		Pin  string `json:"pin,omitempty"`
	}
	NewThread struct {
		Name     string `json:"name"`
		Brief    string `json:"brief,omitempty"`
		Location string `json:"location,omitempty"`
	}
	Message struct {
		Text string `json:"text"`
		// Images go with the text, which names them `[image 1]` and so on.
		Images [][]byte `json:"images,omitempty"`
		// Now stops the running turn so the message goes at once.
		Now bool `json:"now,omitempty"`
	}
	Folder struct {
		Pin string `json:"pin"`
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
	// Seen says when the person saw a thread: on screen, in a window in
	// front, for model.SeenDwell.
	Seen struct {
		At time.Time `json:"at"`
	}
	// FocusOff sets the focus aside (:focus off) or brings it back.
	FocusOff struct {
		Off bool `json:"off"`
	}
	Error struct {
		Error string `json:"error"`
	}
	// Info is the hub process itself. Version is empty for a build without
	// version control data.
	Info struct {
		Version string    `json:"version,omitempty"`
		PID     int       `json:"pid"`
		Started time.Time `json:"started"`
	}
)

// Client talks to a hub.
type Client struct {
	http *http.Client
}

// New returns a client for the hub listening on socket.
func New(socket string) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}}
}

// Ping reports whether a hub answers.
func (c *Client) Ping() error {
	_, err := c.Workspaces()
	return err
}

func (c *Client) Info() (Info, error) {
	var out Info
	return out, c.do("GET", "/hub", nil, &out)
}

// StopHub asks the hub to stop its turns and exit. It returns before the hub
// is gone.
func (c *Client) StopHub() error {
	return c.do("POST", "/hub/stop", nil, nil)
}

// Cost is what a workspace cost, or every workspace for "".
func (c *Client) Cost(workspace string) (model.CostReport, error) {
	var out model.CostReport
	return out, c.do("GET", "/cost?workspace="+url.QueryEscape(workspace), nil, &out)
}

func (c *Client) Workspaces() ([]model.WorkspaceView, error) {
	var out []model.WorkspaceView
	return out, c.do("GET", "/workspaces", nil, &out)
}

func (c *Client) CreateWorkspace(name, pin string) error {
	return c.do("POST", "/workspaces", NewWorkspace{Name: name, Pin: pin}, nil)
}

// OpenFolder is the project of a folder, which the hub makes the first time.
func (c *Client) OpenFolder(dir string) (model.WorkspaceView, error) {
	var out model.WorkspaceView
	return out, c.do("POST", "/open", Folder{Pin: dir}, &out)
}

func (c *Client) SetFolder(name, pin string) error {
	return c.do("PUT", "/workspaces/"+esc(name)+"/folder", Folder{Pin: pin}, nil)
}

func (c *Client) SetLocal(name, option, value string) error {
	return c.do("PUT", "/workspaces/"+esc(name)+"/local", Local{Option: option, Agent: value}, nil)
}

func (c *Client) DeleteWorkspace(name string) error {
	return c.do("DELETE", "/workspaces/"+esc(name), nil, nil)
}

func (c *Client) DeletedWorkspaces() ([]string, error) {
	var out []string
	return out, c.do("GET", "/deleted", nil, &out)
}

func (c *Client) RestoreWorkspace(name string) error {
	return c.do("POST", "/workspaces/"+esc(name)+"/restore", nil, nil)
}

func (c *Client) Artifacts(workspace string) ([]model.Artifact, error) {
	var out []model.Artifact
	return out, c.do("GET", "/workspaces/"+esc(workspace)+"/artifacts", nil, &out)
}

func (c *Client) Artifact(workspace, name string) (model.Artifact, string, error) {
	var out ArtifactText
	err := c.do("GET", "/workspaces/"+esc(workspace)+"/artifacts/"+esc(name), nil, &out)
	return out.Artifact, out.Text, err
}

func (c *Client) EditArtifact(workspace, name, text, baseText string, base int, force bool) (model.Artifact, string, error) {
	var out ArtifactText
	err := c.do("PUT", "/workspaces/"+esc(workspace)+"/artifacts/"+esc(name), ArtifactEdit{Text: text, Base: base, BaseText: baseText, Force: force}, &out)
	return out.Artifact, out.Text, err
}

// MergeArtifact is the merge an edit from version base would get on save,
// without saving it.
func (c *Client) MergeArtifact(workspace, name, text, baseText string, base int) (model.Merge, error) {
	var m model.Merge
	err := c.do("POST", "/workspaces/"+esc(workspace)+"/artifacts/"+esc(name)+"/merge", ArtifactEdit{Text: text, Base: base, BaseText: baseText}, &m)
	return m, err
}

func (c *Client) Threads(workspace string) ([]model.ThreadView, error) {
	var out []model.ThreadView
	return out, c.do("GET", "/workspaces/"+esc(workspace)+"/threads", nil, &out)
}

func (c *Client) OpenThread(workspace, name, brief, location string) error {
	return c.do("POST", "/workspaces/"+esc(workspace)+"/threads", NewThread{Name: name, Brief: brief, Location: location}, nil)
}

func (c *Client) Events(workspace, thread string, tail int) ([]model.Event, error) {
	var out []model.Event
	return out, c.do("GET", fmt.Sprintf("%s/events?tail=%d", threadPath(workspace, thread), tail), nil, &out)
}

func (c *Client) Choices(workspace, thread string) (model.Choices, error) {
	var out model.Choices
	return out, c.do("GET", threadPath(workspace, thread)+"/choices", nil, &out)
}

func (c *Client) Completions(workspace, thread, query string) (model.Completions, error) {
	var out model.Completions
	return out, c.do("GET", threadPath(workspace, thread)+"/completions?q="+url.QueryEscape(query), nil, &out)
}

func (c *Client) Send(workspace, thread, text string, images ...[]byte) error {
	return c.do("POST", threadPath(workspace, thread)+"/messages", Message{Text: text, Images: images}, nil)
}

func (c *Client) SendNow(workspace, thread, text string, images ...[]byte) error {
	return c.do("POST", threadPath(workspace, thread)+"/messages", Message{Text: text, Images: images, Now: true}, nil)
}

func (c *Client) Stop(workspace, thread string) error {
	return c.do("POST", threadPath(workspace, thread)+"/stop", nil, nil)
}

// TakeBack stops the running turn and takes the person's message in it off
// the transcript.
func (c *Client) TakeBack(workspace, thread string) error {
	return c.do("POST", threadPath(workspace, thread)+"/takeback", nil, nil)
}

// Unqueue takes back a queued message; at is when it was queued.
func (c *Client) Unqueue(workspace, thread string, at time.Time) error {
	return c.do("DELETE", threadPath(workspace, thread)+"/queue?at="+url.QueryEscape(at.Format(time.RFC3339Nano)), nil, nil)
}

func (c *Client) Resolve(workspace, thread string) error {
	return c.do("POST", threadPath(workspace, thread)+"/resolve", nil, nil)
}

func (c *Client) Delete(workspace, thread string) error {
	return c.do("DELETE", threadPath(workspace, thread), nil, nil)
}

func (c *Client) Reopen(workspace, thread string) error {
	return c.do("POST", threadPath(workspace, thread)+"/reopen", nil, nil)
}

func (c *Client) Answer(workspace, thread, id string, d model.Decision, msg string) error {
	return c.do("POST", threadPath(workspace, thread)+"/answer", Answer{ID: id, Decision: d, Message: msg}, nil)
}

// Waits is what needs the person in every workspace, oldest first.
// SetFocusOff sets the focus aside, or brings it back. The focus itself is
// the artifact model.FocusDoc in model.HubScope.
func (c *Client) SetFocusOff(off bool) error {
	return c.do("POST", "/focus", FocusOff{Off: off}, nil)
}

func (c *Client) Waits() ([]model.Wait, error) {
	var ws []model.Wait
	return ws, c.do("GET", "/waits", nil, &ws)
}

// Status is how all the work stands, as the attention agent last wrote it.
func (c *Client) Status() (model.Status, error) {
	var s model.Status
	return s, c.do("GET", "/status", nil, &s)
}

// Journal is the newest limit entries of every workspace's journal, newest
// first.
func (c *Client) Journal(limit int) ([]model.JournalEntry, error) {
	var es []model.JournalEntry
	return es, c.do("GET", fmt.Sprintf("/journal?limit=%d", limit), nil, &es)
}

func (c *Client) Seen(workspace, thread string, at time.Time) error {
	return c.do("POST", threadPath(workspace, thread)+"/seen", Seen{At: at}, nil)
}

// Dismiss takes a notice or a failure off the waits list.
func (c *Client) Dismiss(workspace, thread, id string) error {
	return c.do("DELETE", threadPath(workspace, thread)+"/waits/"+esc(id), nil, nil)
}

// Updates streams hub updates until ctx ends or the connection drops. The
// channel is closed when the stream ends; the caller reconnects and reloads.
func (c *Client) Updates(ctx context.Context) (<-chan model.Update, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://hub/updates", nil)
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
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, "http://hub"+path, rd)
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
			return errors.New(e.Error)
		}
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func threadPath(workspace, thread string) string {
	return "/workspaces/" + esc(workspace) + "/threads/" + esc(thread)
}

func esc(s string) string { return url.PathEscape(s) }
