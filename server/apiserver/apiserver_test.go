package apiserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
	"github.com/MahammadAgayev/neoharness/server"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

type echo struct{}

func (echo) Name() string { return "echo" }
func (echo) Run(ctx context.Context, req agent.Request) (agent.Result, error) {
	if strings.HasSuffix(req.Prompt, "crash") {
		return agent.Result{ExitCode: 1, Stderr: "echo: crashed"}, nil
	}
	if req.Prompt == "edit" {
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Edit", ID: "tu1"})
		req.OnEvent(agent.Event{Kind: agent.KindToolDone, ID: "tu1", Output: "edited", File: "a.md"})
	}
	text := "echo: " + req.Prompt
	for _, im := range req.Images {
		text += " +" + im.Type
	}
	req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: text})
	return agent.Result{Text: "ok"}, nil
}

// openDemo opens a project named demo, with a coordinator.
func openDemo(t *testing.T, c *serverapi.Client) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if v, err := c.OpenFolder(dir); err != nil || v.Name != "demo" {
		t.Fatalf("open = %+v, %v", v, err)
	}
	if err := c.OpenCoordinator("demo"); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestClientServerRoundTrip drives the API the way the TUI does: over a real
// unix socket, with the update stream open.
func TestClientServerRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	h, err := server.New(server.Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return echo{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	sock := filepath.Join(home, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(h, serverapi.Info{}, func() {}, nil)}
	go srv.Serve(ln)
	defer srv.Close()

	c := serverapi.New(sock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates, err := c.Updates(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dir := openDemo(t, c)
	if v, err := c.OpenFolder(dir); err != nil || v.Name != "demo" {
		t.Fatalf("the same folder again = %+v, %v", v, err)
	}
	if err := c.OpenSession("demo", "api-tests", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Send("demo", "api-tests", "hello"); err != nil {
		t.Fatal(err)
	}

	timeout := time.After(3 * time.Second)
	for got := false; !got; {
		select {
		case u := <-updates:
			got = u.Kind == model.UpdateEvent && u.Session == "api-tests" && u.Event.Kind == model.EventText && u.Event.Text == "echo: hello"
		case <-timeout:
			t.Fatal("no echo over the update stream")
		}
	}

	if err := c.Send("demo", "api-tests", "see [image 1]", []byte("\x89PNG\r\n\x1a\n")); err != nil {
		t.Fatal(err)
	}
	for got := false; !got; {
		select {
		case u := <-updates:
			got = u.Kind == model.UpdateEvent && u.Event.Kind == model.EventText && u.Event.Text == "echo: see [image 1] +image/png"
		case <-timeout:
			t.Fatal("the image did not reach the agent")
		}
	}

	ps, err := c.Workspaces()
	if err != nil || len(ps) != 1 || ps[0].Name != "demo" {
		t.Fatalf("workspaces = %+v, %v", ps, err)
	}
	vs, err := c.Sessions("demo")
	if err != nil || len(vs) != 3 || vs[0].Name != model.Coordinator {
		t.Fatalf("sessions = %+v, %v", vs, err)
	}
	evs, err := c.Events("demo", "api-tests", 0)
	if err != nil || len(evs) < 2 {
		t.Fatalf("events = %+v, %v", evs, err)
	}
	if err := c.Send("demo", "api-tests", "edit"); err != nil {
		t.Fatal(err)
	}
	for got := false; !got; {
		select {
		case u := <-updates:
			got = u.Kind == model.UpdateEvent && u.Event.Kind == model.EventText && u.Event.Text == "echo: edit"
		case <-timeout:
			t.Fatal("no echo for the edit")
		}
	}
	if r, err := c.Tool("demo", "api-tests", "tu1"); err != nil || r.Output != "edited" || r.File != "a.md" {
		t.Fatalf("tool result = %+v, %v", r, err)
	}
	if err := c.Resolve("demo", "api-tests"); err != nil {
		t.Fatal(err)
	}
	if err := c.Reopen("demo", "api-tests"); err != nil {
		t.Fatal(err)
	}
	if err := c.SendNow("demo", "api-tests", "now"); err != nil {
		t.Fatal(err)
	}
	for got := false; !got; {
		select {
		case u := <-updates:
			got = u.Kind == model.UpdateEvent && u.Session == "api-tests" && u.Event.Kind == model.EventText && u.Event.Text == "echo: now"
		case <-timeout:
			t.Fatal("no echo for a message sent now")
		}
	}
	if _, err := h.WriteArtifact("demo", "api-tests", "plan", "# Plan\n\nold\n"); err != nil {
		t.Fatal(err)
	}
	if a, text, err := c.EditArtifact("demo", "plan", "# Plan\n\nnew\n", "# Plan\n\nold\n", 1, false); err != nil || a.Version != 2 || !a.UserEdit || text != "# Plan\n\nnew\n" {
		t.Fatalf("edit = %+v, %q, %v", a, text, err)
	}
	if _, _, err := c.EditArtifact("demo", "plan", "# Plan\n\nagain\n", "# Plan\n\nold\n", 1, false); err == nil {
		t.Fatal("an edit of the same line from an old version should be refused")
	}
	if _, text, _ := c.Artifact("demo", "plan"); text != "# Plan\n\nnew\n" {
		t.Fatalf("artifact text = %q", text)
	}
	if m, err := c.MergeArtifact("demo", "plan", "# Plan\n\nold\n\nmore\n", "# Plan\n\nold\n", 1); err != nil || !m.Clean || m.Version != 2 || m.Merged != "# Plan\n\nnew\n\nmore\n" {
		t.Fatalf("merge = %+v, %v", m, err)
	}
	if m, _ := c.MergeArtifact("demo", "plan", "# Plan\n\nmine\n", "# Plan\n\nold\n", 1); m.Clean || len(m.Conflicts) != 1 {
		t.Fatalf("conflicting merge = %+v", m)
	}
}

// TestStopRequest checks what `neoharness server stop` relies on: the request
// reaches the process, and listeners get a last update that says the server
// stopped on purpose, so they do not start a new one.
func TestStopRequest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	h, err := server.New(server.Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return echo{} }})
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(home, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 1)
	started := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	srv := &http.Server{Handler: Handler(h, serverapi.Info{Version: "abc", PID: 42, Started: started}, func() { asked <- struct{}{} }, nil)}
	go srv.Serve(ln)
	defer srv.Close()

	c := serverapi.New(sock)
	info, err := c.Info()
	if err != nil || info.Version != "abc" || info.PID != 42 || !info.Started.Equal(started) {
		t.Fatalf("info = %+v, %v", info, err)
	}
	updates, err := c.Updates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.StopServer(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Fatal("the stop request did not reach the process")
	}
	h.Close()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case u, ok := <-updates:
			if !ok {
				t.Fatal("the stream ended without a stopped update")
			}
			if u.Kind != model.UpdateStopped {
				continue
			}
			if _, ok := <-updates; ok {
				t.Fatal("the stream should end after the stopped update")
			}
			return
		case <-timeout:
			t.Fatal("no stopped update")
		}
	}
}

// TestWaitsOverTheAPI: the waits list, seen and dismiss reach the server, and
// the list comes on the update stream when it changes.
func TestWaitsOverTheAPI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	h, err := server.New(server.Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return echo{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	sock := filepath.Join(home, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(h, serverapi.Info{}, func() {}, nil)}
	go srv.Serve(ln)
	defer srv.Close()
	c := serverapi.New(sock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates, err := c.Updates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	openDemo(t, c)
	if ws, err := c.Waits(); err != nil || len(ws) != 0 {
		t.Fatalf("waits = %+v, %v", ws, err)
	}
	if err := c.Send("demo", model.Coordinator, "crash"); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(3 * time.Second)
	var w model.Wait
	for w.ID == "" {
		select {
		case u := <-updates:
			if u.Kind == model.UpdateWaits && len(u.Waits) == 1 && u.Waits[0].Kind == model.WaitFailed {
				w = u.Waits[0]
			}
		case <-timeout:
			t.Fatal("no waits update")
		}
	}
	if ws, _ := c.Waits(); len(ws) != 1 || ws[0].ID != w.ID || ws[0].Kind != model.WaitFailed {
		t.Fatalf("waits = %+v", ws)
	}
	if err := c.Dismiss("demo", model.Coordinator, w.ID); err != nil {
		t.Fatal(err)
	}
	if ws, _ := c.Waits(); len(ws) != 0 {
		t.Fatalf("waits after the dismiss = %+v", ws)
	}
}

// newAPI serves a server with the echo agent over a unix socket in a new
// home, and returns its client.
func newAPI(t *testing.T) (*server.Server, *serverapi.Client) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	h, err := server.New(server.Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return echo{} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	sock := filepath.Join(home, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(h, serverapi.Info{}, func() {}, nil)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return h, serverapi.New(sock)
}

// A workspace, session or artifact that is not there is not found, apart
// from a bad request, so a client can tell the two.
func TestWhatIsNotThereIsNotFound(t *testing.T) {
	_, c := newAPI(t)
	openDemo(t, c)
	p := "demo"
	for name, err := range map[string]error{
		"workspace": c.Stop("nope", "x"),
		"session":   c.Stop(p, "nope"),
		"artifact":  func() error { _, _, err := c.Artifact(p, "nope"); return err }(),
	} {
		if !errors.Is(err, model.ErrNotFound) || !strings.Contains(err.Error(), "no "+name) {
			t.Errorf("%s: %v, want not found", name, err)
		}
	}
	if err := c.SetLocal(p, "textwidth", "wide"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("a bad value: %v", err)
	}
}
