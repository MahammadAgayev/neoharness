package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/lua"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// fake is a scripted agent. Each turn calls script, which may block, emit
// events, or call back into the server the way an MCP tool call would.
type fake struct {
	mu     sync.Mutex
	reqs   []agent.Request
	script func(ctx context.Context, req agent.Request) agent.Result
}

func (f *fake) Name() string { return "fake" }

func (f *fake) Efforts() []string { return []string{"low", "high"} }

func (f *fake) Models(context.Context) []agent.Model {
	return []agent.Model{{Name: "big", Label: "Big", Version: "model-a-1"}, {Name: "small"}}
}

func (f *fake) Run(ctx context.Context, req agent.Request) (agent.Result, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	script := f.script
	f.mu.Unlock()
	if script == nil {
		if req.OnEvent != nil {
			req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "ok"})
		}
		return agent.Result{Text: "ok"}, nil
	}
	return script(ctx, req), nil
}

func (f *fake) requests() []agent.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agent.Request(nil), f.reqs...)
}

func newServer(t *testing.T, f *fake) *Server {
	t.Helper()
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }, MCPPort: 4242})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

// CreateWorkspace makes a workspace with one session, as most tests of the
// turns use. pin is a folder.
func (h *Server) CreateWorkspace(name, pin string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.create(name, pin)
	if err != nil {
		return err
	}
	_, err = h.addSession(ws, firstSession, protocol.Location{Dir: pin})
	return err
}

func pinned(t *testing.T, h *Server, name string) {
	t.Helper()
	if err := h.CreateWorkspace(name, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// onlyProject is the name of the one workspace: a server that starts again
// renames a test's "demo" to its path's name.
func onlyProject(t *testing.T, h *Server) string {
	t.Helper()
	ws := h.Workspaces()
	if len(ws) != 1 {
		t.Fatalf("%d workspaces, want one", len(ws))
	}
	return ws[0].Name
}

func view(t *testing.T, h *Server, p, name string) protocol.SessionView {
	t.Helper()
	vs, err := h.Sessions(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no session %s", name)
	return protocol.SessionView{}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func stateIs(t *testing.T, h *Server, p, name string, s protocol.State) {
	t.Helper()
	eventually(t, name+" to be "+string(s), func() bool { return view(t, h, p, name).State == s })
}

func TestTurnLifecycleAndResume(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		<-gate
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Read", Detail: "a.go"})
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "done"})
		return agent.Result{Text: "done", Tools: 1}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")

	if err := h.Send("demo", protocol.User, firstSession, "hello"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)

	if err := h.Send("demo", protocol.User, firstSession, "again"); err != nil {
		t.Fatal(err)
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)

	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d turns, want 2", len(reqs))
	}
	if reqs[0].Resume || !reqs[1].Resume || reqs[0].Conversation != reqs[1].Conversation {
		t.Errorf("first turn must create the session and the second resume it: %+v / %+v", reqs[0], reqs[1])
	}
	if reqs[0].Harness.URL != "http://127.0.0.1:4242/mcp" || reqs[0].Harness.Token == "" {
		t.Errorf("turn not wired to the MCP server: %+v", reqs[0])
	}

	evs, _ := h.Events("demo", firstSession, 0)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, string(e.Kind))
	}
	want := "message tool text turn message tool text turn"
	if strings.Join(kinds, " ") != want {
		t.Errorf("events = %v, want %s", kinds, want)
	}
}

func TestMessagesQueueWhileBusyAndBatch(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		<-gate
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api-tests", "write tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api-tests", protocol.StateRunning)
	_ = h.Send("demo", "auth-refactor", "api-tests", "touching session.go?")
	_ = h.Send("demo", protocol.User, "api-tests", "also add a benchmark")
	if v := view(t, h, "demo", "api-tests"); v.Queued != 2 {
		t.Fatalf("queued = %d, want 2", v.Queued)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	stateIs(t, h, "demo", "api-tests", protocol.StateIdle)

	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d turns, want 2 (queued messages go in one turn)", len(reqs))
	}
	if reqs[0].Harness.URL == "" {
		t.Errorf("every turn reaches the harness: %+v", reqs[0])
	}
	if !strings.HasPrefix(reqs[0].Prompt, "Message from builder:\nwrite tests") {
		t.Errorf("first prompt = %q", reqs[0].Prompt)
	}
	p := reqs[1].Prompt
	if !strings.Contains(p, "Message from auth-refactor:\ntouching session.go?") || !strings.Contains(p, "also add a benchmark") {
		t.Errorf("batched prompt = %q", p)
	}
	if strings.Contains(p, "Message from user") {
		t.Error("the user's own words are not labelled")
	}
}

func TestAQueuedMessageJoinsTheTranscriptWhenItsTurnStarts(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "reply"})
		<-gate
		return agent.Result{Text: "reply"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "first")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	_ = h.Send("demo", protocol.User, firstSession, "second")
	if v := view(t, h, "demo", firstSession); len(v.Pending) != 1 || v.Pending[0].Text != "second" {
		t.Fatalf("pending = %+v, want the second message", v.Pending)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	evs, _ := h.Events("demo", firstSession, 0)
	var got []string
	for _, e := range evs {
		if e.Kind == protocol.EventMessage || e.Kind == protocol.EventText {
			got = append(got, e.Text)
		}
	}
	if want := "first reply second reply"; strings.Join(got, " ") != want {
		t.Errorf("transcript = %q, want %q: a queued message comes after the reply it waited for", strings.Join(got, " "), want)
	}
	if v := view(t, h, "demo", firstSession); len(v.Pending) != 0 {
		t.Errorf("pending after the turn = %+v", v.Pending)
	}
}

func TestNamesAreChecked(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api-tests", ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api-tests", "Bad Name", "user"} {
		if err := h.OpenSession("demo", firstSession, name, ""); err == nil {
			t.Errorf("OpenSession(%q) should fail", name)
		}
	}
	if err := h.Send("demo", protocol.User, "nobody", "hi"); err == nil {
		t.Error("sending to a missing session should fail")
	}
	if err := h.Send("demo", "api-tests", "api-tests", "hi"); err == nil {
		t.Error("a session messaging itself should fail")
	}
}

func TestPermissionWaitsForTheUser(t *testing.T) {
	type outcome struct {
		ok  bool
		msg string
	}
	results := make(chan outcome, 4)
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, q := range []agent.Permission{
			{Tool: "Bash", Detail: "go test ./...", Scope: "go test"},
			{Tool: "Bash", Detail: "go test ./server", Scope: "go test"},
			{Tool: "Bash", Detail: "go vet ./...", Scope: "go vet"},
		} {
			ok, msg := h.Permission(ctx, "demo", firstSession, q)
			results <- outcome{ok, msg}
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "run tests")

	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	v := view(t, h, "demo", firstSession)
	if v.Permission == nil || v.Permission.Tool != "Bash" || v.Permission.Detail != "go test ./..." || v.Permission.Scope != "go test" {
		t.Fatalf("permission = %+v", v.Permission)
	}
	if err := h.Answer("demo", firstSession, v.Permission.ID, protocol.Always, ""); err != nil {
		t.Fatal(err)
	}
	if r := <-results; !r.ok {
		t.Fatal("allowed call was denied")
	}
	// The rule allows the next `go test` without asking.
	if r := <-results; !r.ok {
		t.Fatal("always-allow rule did not apply")
	}
	// But not another go command: the rule is its scope, not its first word.
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if err := h.Answer("demo", firstSession, "", protocol.Deny, "too risky"); err != nil {
		t.Fatal(err)
	}
	if r := <-results; r.ok || r.msg != "too risky" {
		t.Fatalf("deny = %+v", r)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
}

// A CLI that asks over its own protocol reaches the person through the
// request's Permit, with the same card and rules as the harness tool.
func TestRequestPermitAsksThePerson(t *testing.T) {
	results := make(chan bool, 2)
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for i := 0; i < 2; i++ {
			ok, _ := req.Permit(ctx, agent.Permission{Tool: "shell", Detail: "git push", Scope: "git push"})
			results <- ok
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "push")

	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	v := view(t, h, "demo", firstSession)
	if v.Permission == nil || v.Permission.Tool != "shell" || v.Permission.Scope != "git push" {
		t.Fatalf("permission = %+v", v.Permission)
	}
	if err := h.Answer("demo", firstSession, v.Permission.ID, protocol.Always, ""); err != nil {
		t.Fatal(err)
	}
	if !<-results || !<-results {
		t.Fatal("an allowed call, or one its rule covers, was denied")
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
}

// A CLI that makes its own conversation ids gets its id back on the next
// turn, with Resume.
func TestTheNextTurnResumesTheConversationTheAgentNamed(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "ok"})
		if req.Resume {
			return agent.Result{Text: "ok"}
		}
		return agent.Result{Text: "ok", Conversation: "ses_1"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "one")
	eventually(t, "the first turn", func() bool {
		return view(t, h, "demo", firstSession).State == protocol.StateIdle && len(f.requests()) == 1
	})
	_ = h.Send("demo", protocol.User, firstSession, "two")
	eventually(t, "the second turn", func() bool { return len(f.requests()) == 2 })
	if r := f.requests()[1]; r.Conversation != "ses_1" || !r.Resume {
		t.Fatalf("second turn: conversation %q, resume %v; want ses_1, true", r.Conversation, r.Resume)
	}
}

func TestPendingPermissionIsDeniedWhenTheTurnEnds(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	done := make(chan bool)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		go func() {
			ok, _ := h.Permission(context.Background(), "demo", firstSession, agent.Permission{Tool: "Write", Detail: "x"})
			done <- ok
		}()
		eventually(t, "permission to be pending", func() bool { return view(t, h, "demo", firstSession).Permission != nil })
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "go")
	if <-done {
		t.Fatal("a permission outliving its turn must be denied")
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
}

func TestResolveRefusesMessagesAndReopenKeepsSession(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "partial"})
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", firstSession, "docs", "write docs")
	stateIs(t, h, "demo", "docs", protocol.StateRunning)

	// Resolving a running session cancels its turn.
	if err := h.Resolve("demo", firstSession, "docs"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateResolved)
	if err := h.Send("demo", "api", "docs", "more"); err == nil {
		t.Fatal("a resolved session must refuse another session's messages")
	}

	if err := h.Reopen("demo", "docs"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	_ = h.Send("demo", protocol.User, "docs", "continue")
	gate <- struct{}{}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	reqs := f.requests()
	last := reqs[len(reqs)-1]
	if !last.Resume || last.Conversation != reqs[0].Conversation {
		t.Errorf("reopened session must resume its session: %+v", last)
	}
}

func TestLoopGuardPausesAgentPingPong(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	h.cfg.MaxAgentTurns = 3
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", protocol.User, "a", "")
	for i := range 4 {
		_ = h.Send("demo", firstSession, "a", "ping")
		if i < 3 {
			stateIs(t, h, "demo", "a", protocol.StateIdle)
		}
	}
	stateIs(t, h, "demo", "a", protocol.StateWaiting)
	if v := view(t, h, "demo", "a"); v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("view = %+v", v)
	}
	if n := len(f.requests()); n != 3 {
		t.Fatalf("%d turns ran, want 3", n)
	}
	// The user writing lifts the pause and the queued message goes too.
	_ = h.Send("demo", protocol.User, "a", "carry on")
	stateIs(t, h, "demo", "a", protocol.StateIdle)
	if n := len(f.requests()); n != 4 {
		t.Fatalf("%d turns ran, want 4", n)
	}
}

func TestRestartReportsTheLostTurn(t *testing.T) {
	block := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return agent.Result{Text: "ok"}
	}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	factory := func(string, entities.Workspace, entities.Session) agent.Agent { return f }
	h, err := New(Config{Factory: factory})
	if err != nil {
		t.Fatal(err)
	}
	_ = h.CreateWorkspace("demo", t.TempDir())
	_ = h.Send("demo", protocol.User, firstSession, "work")
	eventually(t, "turn to start", func() bool { return len(f.requests()) == 1 })

	// Simulate a crash: the turn is on disk as in flight.
	ths, _ := store.Sessions("demo")
	if len(ths[0].InFlight) != 1 {
		t.Fatalf("in-flight not persisted: %+v", ths[0])
	}
	h2, err := New(Config{Factory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	demo := onlyProject(t, h2)
	evs, _ := h2.Events(demo, firstSession, 1)
	if len(evs) != 1 || evs[0].Kind != protocol.EventError || !strings.Contains(evs[0].Text, "lost") {
		t.Fatalf("last event = %+v", evs)
	}
	if v := view(t, h2, demo, firstSession); v.State != protocol.StateIdle {
		t.Fatalf("state after restart = %s", v.State)
	}
	close(block)
	h.Close()
}

// TestCloseDoesNotWaitForeverOnAStuckTurn: a turn whose agent ignores the
// cancel must not keep the program from quitting.
func TestCloseDoesNotWaitForeverOnAStuckTurn(t *testing.T) {
	defer func(d time.Duration) { closeWait = d }(closeWait)
	closeWait = 100 * time.Millisecond
	block := make(chan struct{})
	f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
		<-block
		return agent.Result{}
	}}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "work")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	done := make(chan struct{})
	go func() { h.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close still waits for the stuck turn")
	}
	// The turn must not write into the next test's home.
	close(block)
	h.Close()
}

func TestSubscribersSeeUpdates(t *testing.T) {
	h := newServer(t, &fake{})
	ch, stop := h.Subscribe()
	defer stop()
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "hi")
	var sawEvent, sawSession bool
	timeout := time.After(2 * time.Second)
	for !sawEvent || !sawSession {
		select {
		case u := <-ch:
			sawEvent = sawEvent || (u.Kind == protocol.UpdateEvent && u.Event.Kind == protocol.EventText)
			sawSession = sawSession || u.Kind == protocol.UpdateSession
		case <-timeout:
			t.Fatal("no updates")
		}
	}
}

func TestCompletionsCommandsFilesAndSessions(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		return agent.Result{Text: "ok", Commands: []string{"simplify", "review"}}
	}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	lists := 0
	h, err := New(Config{
		Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f },
		Files: func(ctx context.Context, l protocol.Location, query string) ([]string, bool, error) {
			lists++
			return []string{"main.go", "go.mod"}, false, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", protocol.User, "api", ""); err != nil {
		t.Fatal(err)
	}

	c, err := h.Completions("demo", firstSession, "")
	if err != nil {
		t.Fatal(err)
	}
	// The server's own commands are there before any turn.
	if strings.Join(c.Commands, " ") != "model effort clear compact" || c.CommandHelp["model"] == "" || strings.Join(c.Sessions, " ") != "api" || len(c.Files) != 2 {
		t.Fatalf("before any turn: %+v", c)
	}

	if err := h.Send("demo", protocol.User, firstSession, "hi"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn's commands", func() bool {
		c, _ := h.Completions("demo", firstSession, "")
		return strings.Join(c.Commands, " ") == "simplify review model effort clear compact"
	})
	// api has had no turn, but stands in the same folder.
	c, _ = h.Completions("demo", "api", "")
	if strings.Join(c.Commands, " ") != "simplify review model effort clear compact" || strings.Join(c.Sessions, " ") != firstSession {
		t.Fatalf("api: %+v", c)
	}
	if lists != 1 {
		t.Errorf("listed the folder %d times, want 1 cached", lists)
	}
}

type terminalFake struct{ fake }

func (*terminalFake) TerminalCommands() map[string]string {
	return map[string]string{"goal": "set a goal", "automation": "manage schedules"}
}

func (*terminalFake) OpenTerminalCommand(_, text string) []string {
	return []string{"agent", "--prompt", text}
}

func TestTerminalCommandsOpenOutsideTheChat(t *testing.T) {
	f := &terminalFake{}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", protocol.User, "work", ""); err != nil {
		t.Fatal(err)
	}
	c, err := h.Completions("demo", "work", "")
	if err != nil || c.CommandHelp["goal"] == "" || c.CommandHelp["automation"] == "" {
		t.Fatalf("completions: %+v, %v", c, err)
	}
	for _, text := range []string{"/goal pause", "/automation list"} {
		command, err := h.SendFromTerminal("demo", "work", text)
		if err != nil || command.Dir == "" || !slices.Equal(command.Args, []string{"agent", "--prompt", text}) {
			t.Fatalf("%s: %+v, %v", text, command, err)
		}
	}
	if got := view(t, h, "demo", "work"); got.State != protocol.StateIdle || got.Queued != 0 {
		t.Fatalf("a terminal command entered the chat queue: %+v", got)
	}
}

func TestComposeNotesSessionMentions(t *testing.T) {
	sessions := map[string]*session{"api": {}, firstSession: {}}
	got := compose([]entities.Message{{From: protocol.User, Text: "compare @api and @builder, not @api.go, @nope or a@api"}}, sessions)
	if strings.Count(got, "read_session") != 2 || !strings.Contains(got, "@api is the session api") || !strings.Contains(got, "@builder is the session") {
		t.Fatalf("prompt = %q", got)
	}
	if strings.Contains(got, "nope is the session") {
		t.Fatal("an unknown name got a note")
	}
}

func TestReadSessionNeedsATailAndFilters(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	for _, m := range []string{"first", "the token bug", "third"} {
		if err := h.Send("demo", protocol.User, firstSession, m); err != nil {
			t.Fatal(err)
		}
	}
	// A queued message joins the transcript when its turn starts.
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if _, err := h.ReadSession("demo", firstSession, 0, ""); err == nil {
		t.Fatal("tail 0 should fail")
	}
	if _, err := h.ReadSession("demo", firstSession, MaxReadTail+1, ""); err == nil {
		t.Fatal("a tail over the limit should fail")
	}
	evs, err := h.ReadSession("demo", firstSession, 5, "TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Text != "the token bug" {
		t.Fatalf("query: %+v", evs)
	}
}

// A session that reads another gets the events it asked for: results are
// counts for the TUI, not lines of the transcript.
func TestReadSessionLeavesOutToolResults(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, id := range []string{"tu1", "tu2", "tu3"} {
			req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Read", ID: id})
			req.OnEvent(agent.Event{Kind: agent.KindToolDone, ID: id, Output: "x"})
		}
		return agent.Result{Text: "done", Tools: 3}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "read"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	evs, err := h.ReadSession("demo", firstSession, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if e.Kind == protocol.EventToolDone {
			t.Fatalf("read_session got a tool result event: %+v", evs)
		}
	}
	if len(evs) != 3 {
		t.Fatalf("tail 3 gave %d events", len(evs))
	}
}

func TestDeleteStopsTheTurnAndRemovesTheSession(t *testing.T) {
	ended := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		<-ctx.Done()
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "late"})
		close(ended)
		return agent.Result{ExitCode: 1}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", protocol.User, "api", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", protocol.StateRunning)
	ch, stop := h.Subscribe()
	defer stop()

	if err := h.Delete("demo", "api"); err != nil {
		t.Fatal(err)
	}
	<-ended
	h.Close()
	if _, err := os.Stat(store.SessionDir("demo", "api")); !os.IsNotExist(err) {
		t.Fatalf("the session folder is still there or came back: %v", err)
	}
	if vs, _ := h.Sessions("demo"); len(vs) != 1 {
		t.Fatalf("sessions = %+v", vs)
	}
	deleted := false
	for len(ch) > 0 {
		if u := <-ch; u.Kind == protocol.UpdateDeleted && u.Session == "api" {
			deleted = true
		}
	}
	if !deleted {
		t.Error("subscribers were not told")
	}
}

func TestStatusUsageAddsCostAndReadsBranch(t *testing.T) {
	f := &fake{}
	turn := 0
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		turn++
		return agent.Result{Text: "ok", Model: "claude-opus-5[1m]", Context: 1000 * turn, ContextWindow: 1000000, Cost: 0.5}
	}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{
		Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f },
		Branch:  func(context.Context, protocol.Location) (string, error) { return "main", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	for _, m := range []string{"one", "two"} {
		if err := h.Send("demo", protocol.User, firstSession, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	eventually(t, "both turns and the branch", func() bool {
		v := view(t, h, "demo", firstSession)
		sp, _ := h.Cost("demo")
		return sp.Total == 1.0 && v.Context == 2000 && v.Branch == "main"
	})
	v := view(t, h, "demo", firstSession)
	if v.Model != "claude-opus-5[1m]" || v.ContextWindow != 1000000 {
		t.Fatalf("view = %+v", v)
	}
}

func TestClearStartsANewSession(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		<-gate
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "ok"})
		return agent.Result{Text: "ok", Context: 5000, ContextWindow: 100000}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	h.Send("demo", protocol.User, firstSession, "remember pelican")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	if err := h.Send("demo", protocol.User, firstSession, "/clear"); err == nil {
		t.Fatal("/clear during a turn should fail")
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)

	if err := h.Send("demo", protocol.User, firstSession, " /clear "); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", firstSession); v.Context != 0 || v.Queued != 0 {
		t.Fatalf("after /clear: %+v", v)
	}
	h.Send("demo", protocol.User, firstSession, "what word?")
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)

	reqs := f.requests()
	if len(reqs) != 2 || reqs[1].Resume || reqs[1].Conversation == reqs[0].Conversation {
		t.Fatalf("the turn after /clear must start a new session: %+v", reqs)
	}
	if strings.Contains(reqs[1].Prompt, "/clear") {
		t.Fatal("/clear reached Claude")
	}
	evs, _ := h.Events("demo", firstSession, 0)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, string(e.Kind))
	}
	if !strings.Contains(strings.Join(kinds, " "), "turn clear message") {
		t.Fatalf("events = %v", kinds)
	}
}

func TestModelAndEffortLastAcrossTurns(t *testing.T) {
	h := newServer(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, entities.Workspace, entities.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "/effort huge"); err == nil {
		t.Fatal("an unknown effort should fail")
	}
	for _, m := range []string{"/model sonnet", "/effort high", "one", "two", "/model default", "three"} {
		if err := h.Send("demo", protocol.User, firstSession, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d turns, want 3: the commands are not turns", len(reqs))
	}
	for i, want := range []string{"sonnet", "sonnet", ""} {
		if reqs[i].Model != want || reqs[i].Effort != "high" {
			t.Errorf("turn %d: model %q effort %q", i, reqs[i].Model, reqs[i].Effort)
		}
	}
}

func TestBareModelAndEffortSayTheChoiceInsteadOfGoingToTheAgent(t *testing.T) {
	h := newServer(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, entities.Workspace, entities.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	notes := func() []string {
		evs, _ := h.Events("demo", firstSession, 50)
		var out []string
		for _, e := range evs {
			if e.Kind == protocol.EventNote {
				out = append(out, e.Text)
			}
		}
		return out
	}
	for _, m := range []string{"/model", "/effort"} {
		n := len(notes())
		if err := h.Send("demo", protocol.User, firstSession, m); err != nil {
			t.Fatal(err)
		}
		eventually(t, m+" note", func() bool { return len(notes()) == n+1 })
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if n := len(f.requests()); n != 0 {
		t.Fatalf("%d turns, want 0: a bare /model is not a message to the agent", n)
	}
	got := notes()
	if !strings.Contains(got[0], "/model <name>") || !strings.Contains(got[0], "big (model-a-1), small") || !strings.Contains(got[1], "next turn: low, high") {
		t.Fatalf("notes = %q", got)
	}
}

func TestChoicesListTheAgentsModelsAndWhatTheSessionHas(t *testing.T) {
	h := newServer(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, entities.Workspace, entities.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "/model big"); err != nil {
		t.Fatal(err)
	}
	c, err := h.Choices("demo", firstSession)
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "big" || len(c.Models) != 2 || c.Models[0].Version != "model-a-1" || len(c.Efforts) != 2 {
		t.Fatalf("choices = %+v", c)
	}
}

func TestCompactStartsANewSessionFromASummary(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		text := "ok"
		if strings.Contains(req.Prompt, "Reply with only the summary") {
			text = "SUMMARY: pelican"
		}
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: text})
		return agent.Result{Text: text}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "/compact"); err == nil {
		t.Fatal("/compact before any turn should fail")
	}
	for _, m := range []string{"remember pelican", "/compact the word", "what word?", "and now?"} {
		if err := h.Send("demo", protocol.User, firstSession, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	r := f.requests()
	if len(r) != 4 {
		t.Fatalf("%d turns", len(r))
	}
	if !strings.Contains(r[1].Prompt, "Focus on: the word") || !r[1].Resume || r[1].Conversation != r[0].Conversation {
		t.Errorf("the summary turn runs in the old session: %+v", r[1])
	}
	if r[2].Resume || r[2].Conversation == r[0].Conversation || !strings.HasPrefix(r[2].Prompt, "This conversation continues") ||
		!strings.Contains(r[2].Prompt, "SUMMARY: pelican") || !strings.HasSuffix(r[2].Prompt, "what word?") {
		t.Errorf("the turn after /compact: %+v", r[2])
	}
	if !r[3].Resume || strings.Contains(r[3].Prompt, "SUMMARY") {
		t.Errorf("the summary goes only into the first message: %+v", r[3])
	}
}

func TestAgentCompactionAddsANoteWithoutStartingANewConversation(t *testing.T) {
	f := &fake{script: func(_ context.Context, req agent.Request) agent.Result {
		if req.Prompt == "first" {
			req.OnEvent(agent.Event{Kind: agent.KindCompacted})
		}
		return agent.Result{Text: "ok"}
	}}
	h := newServer(t, f)
	pinned(t, h, "demo")
	for _, prompt := range []string{"first", "second"} {
		if err := h.Send("demo", protocol.User, firstSession, prompt); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	events, err := h.Events("demo", firstSession, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e protocol.Event) bool {
		return e.Kind == protocol.EventNote && e.Text == "The agent compacted its context."
	}) {
		t.Fatal("the saved transcript has no compaction note")
	}
	reqs := f.requests()
	if len(reqs) != 2 || !reqs[1].Resume || reqs[1].Conversation != reqs[0].Conversation {
		t.Fatalf("want the next message to resume the compacted conversation: %+v", reqs)
	}
}

func TestSendNowInterruptsTheTurn(t *testing.T) {
	for _, c := range []struct{ started, queued bool }{{true, false}, {false, false}, {true, true}} {
		started, queued := c.started, c.queued
		t.Run(fmt.Sprintf("started=%v,queued=%v", started, queued), func(t *testing.T) {
			var err error
			f := &fake{}
			f.script = func(ctx context.Context, req agent.Request) agent.Result {
				if strings.Contains(req.Prompt, "now") {
					return agent.Result{Text: "ok"}
				}
				if started {
					req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "working"})
				}
				<-ctx.Done()
				return agent.Result{ExitCode: -1}
			}
			h := newServer(t, f)
			pinned(t, h, "demo")
			if err := h.Send("demo", protocol.User, firstSession, "long task"); err != nil {
				t.Fatal(err)
			}
			stateIs(t, h, "demo", firstSession, protocol.StateRunning)
			if queued {
				if err := h.Send("demo", protocol.User, firstSession, "stop, do this now"); err != nil {
					t.Fatal(err)
				}
				err = h.SendNow("demo", firstSession, "")
			} else {
				err = h.SendNow("demo", firstSession, "stop, do this now")
			}
			if err != nil {
				t.Fatal(err)
			}
			stateIs(t, h, "demo", firstSession, protocol.StateIdle)

			reqs := f.requests()
			if len(reqs) != 2 {
				t.Fatalf("%d turns, want 2", len(reqs))
			}
			p := reqs[1].Prompt
			if !strings.Contains(p, "stop, do this now") {
				t.Fatalf("second prompt = %q", p)
			}
			if strings.Contains(p, "long task") != !started {
				t.Errorf("second prompt = %q; the stopped message goes again only if Claude never saw it", p)
			}
			evs, _ := h.Events("demo", firstSession, 50)
			var kinds []string
			for _, e := range evs {
				if e.Kind == protocol.EventError {
					t.Errorf("an interrupt is not an error: %q", e.Text)
				}
				if e.Kind == protocol.EventNote {
					kinds = append(kinds, e.Text)
				}
			}
			if !slices.Contains(kinds, "Interrupted.") {
				t.Errorf("notes = %q", kinds)
			}
		})
	}
}

func TestShellCommandRunsWithoutATurnAndReachesTheNextPrompt(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{}
	var ran []string
	var mu sync.Mutex
	h, err := New(Config{
		Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f },
		MCPPort: 4242,
		Shell: func(ctx context.Context, l protocol.Location, command string) (string, int, error) {
			mu.Lock()
			ran = append(ran, l.Dir+" $ "+command)
			mu.Unlock()
			return "no such file\n", 2, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	dir := t.TempDir()
	if err := h.CreateWorkspace("demo", dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", protocol.User, firstSession, "!"); err == nil {
		t.Error("! alone should ask for a command")
	}
	if err := h.Send("demo", protocol.User, firstSession, "!ls nope"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command to end", func() bool {
		evs, _ := h.Events("demo", firstSession, 10)
		return len(evs) > 0 && evs[len(evs)-1].Kind == protocol.EventShell && evs[len(evs)-1].Text != ""
	})
	mu.Lock()
	if len(ran) != 1 || ran[0] != dir+" $ ls nope" {
		t.Fatalf("ran = %q", ran)
	}
	mu.Unlock()
	if n := len(f.requests()); n != 0 {
		t.Fatalf("! started %d turns", n)
	}
	evs, _ := h.Events("demo", firstSession, 10)
	last := evs[len(evs)-1]
	if last.Exit != 2 || last.Detail != "ls nope" || evs[len(evs)-2].ID != last.ID {
		t.Fatalf("events = %+v", evs)
	}

	if err := h.Send("demo", protocol.User, firstSession, "why did it fail?"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	_ = h.Send("demo", protocol.User, firstSession, "and now?")
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	reqs := f.requests()
	want := "<bash-input>ls nope</bash-input>\n<bash-stdout>no such file\n</bash-stdout>\n<bash-exit-code>2</bash-exit-code>\n\n---\n\nwhy did it fail?"
	if len(reqs) != 2 || reqs[0].Prompt != want {
		t.Fatalf("first prompt = %q", reqs[0].Prompt)
	}
	if strings.Contains(reqs[1].Prompt, "bash-input") {
		t.Error("the command went to Claude twice")
	}
}

func TestFailedToolCallIsRecordedOnItsID(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Bash", Detail: "git push", ID: "tu1"})
		req.OnEvent(agent.Event{Kind: agent.KindToolFailed, ID: "tu1", Text: "denied"})
		return agent.Result{Text: "done", Tools: 1}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "push"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	evs, _ := h.Events("demo", firstSession, 0)
	var tools []protocol.Event
	for _, e := range evs {
		if e.Kind == protocol.EventTool {
			tools = append(tools, e)
		}
	}
	if len(tools) != 2 || tools[0].ID != "tu1" || tools[1].ID != "tu1" || tools[1].Exit != 1 || tools[1].Text != "denied" {
		t.Fatalf("tool events = %+v", tools)
	}
}

func TestToolResultIsKeptOutOfTheTranscript(t *testing.T) {
	f := &fake{}
	out := strings.Repeat("x", 4096)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Edit", Detail: "a.md", ID: "tu1"})
		req.OnEvent(agent.Event{Kind: agent.KindToolDone, ID: "tu1", Output: out, File: "a.md",
			Hunks: []agent.Hunk{{OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1, Lines: []string{"-a", "+b"}}}})
		return agent.Result{Text: "done", Tools: 1}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "edit"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	r, err := store.Tool("demo", firstSession, "tu1")
	want := protocol.ToolResult{ID: "tu1", Output: out, File: "a.md", Hunks: []protocol.Hunk{{OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1, Lines: []string{"-a", "+b"}}}}
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("kept result = %+v, %v", r, err)
	}
	evs, _ := h.Events("demo", firstSession, 0)
	var done []protocol.Event
	for _, e := range evs {
		if strings.Contains(e.Text, out) {
			t.Fatalf("the output is in the transcript: %+v", e.Kind)
		}
		if e.Kind == protocol.EventToolDone {
			done = append(done, e)
		}
	}
	if len(done) != 1 || done[0].ID != "tu1" || done[0].Added != 1 || done[0].Removed != 1 || done[0].Rows != 1 {
		t.Fatalf("tool done events = %+v, want one with +1 -1 and 1 row", done)
	}
	if got, err := h.Tool("demo", firstSession, "tu1"); err != nil || got.Output != out {
		t.Fatalf("Tool = %d bytes, %v", len(got.Output), err)
	}
	if _, err := h.Tool("demo", firstSession, "tu9"); err == nil || !strings.Contains(err.Error(), "no result") {
		t.Errorf("a result never kept: %v", err)
	}
}

func TestContextFollowsTheTurn(t *testing.T) {
	gate, seen := make(chan struct{}), make(chan struct{})
	f := &fake{}
	turns := 0
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		turns++
		// The first turn tells the window; only then does the context
		// follow a turn.
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Read", Tokens: 5000})
		if turns == 1 {
			return agent.Result{Text: "done", Context: 1000, ContextWindow: 200000}
		}
		seen <- struct{}{}
		<-gate
		return agent.Result{Text: "done", Context: 6000, ContextWindow: 200000}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if err := h.Send("demo", protocol.User, firstSession, "again"); err != nil {
		t.Fatal(err)
	}
	<-seen
	first := func() protocol.SessionView {
		vs, _ := h.Sessions("demo")
		for _, v := range vs {
			if v.Name == firstSession {
				return v
			}
		}
		return protocol.SessionView{}
	}
	if c := first().Context; c != 5000 {
		t.Fatalf("context during the turn = %d, want 5000", c)
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if c := first().Context; c != 6000 {
		t.Fatalf("context after the turn = %d, want 6000", c)
	}
}

func TestALostConversationStartsANewOne(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if req.Resume {
			return agent.Result{ExitCode: 1, Lost: true}
		}
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "ok"})
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	for _, msg := range []string{"first", "second"} {
		if err := h.Send("demo", protocol.User, firstSession, msg); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	last := reqs[2]
	if last.Resume || last.Conversation == reqs[0].Conversation || !strings.Contains(last.Prompt, "second") {
		t.Fatalf("the message should go again in a new conversation: %+v", last)
	}
}

func TestConfigModelUnlessTheSessionChoseOne(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{}
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }, MCPPort: 4242,
		Agents: map[string]Defaults{"big": {Model: "opus"}, "small": {Model: "haiku"}}, Agent: "big"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	for _, msg := range []string{"one", "/model sonnet", "two", "/model default", "three"} {
		if err := h.Send("demo", protocol.User, firstSession, msg); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	}
	var got []string
	for _, r := range f.requests() {
		got = append(got, r.Model)
	}
	if !slices.Equal(got, []string{"opus", "sonnet", "opus"}) {
		t.Fatalf("models = %q", got)
	}
	if err := h.SetLocal("demo", "agent", "nope"); err == nil {
		t.Error("an agent not in the config should be refused")
	}
	if err := h.SetLocal("demo", "agent", "small"); err != nil {
		t.Fatal(err)
	}
	_ = h.Send("demo", protocol.User, firstSession, "four")
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if reqs := f.requests(); reqs[len(reqs)-1].Model != "haiku" {
		t.Fatalf("model = %q after :setlocal agent=small", reqs[len(reqs)-1].Model)
	}
	if err := h.SetLocal("demo", "agent", ""); err != nil {
		t.Fatal(err)
	}
	if v := h.Workspaces()[0]; v.Agent != "big" || !slices.Equal(v.AgentNames, []string{"big", "small"}) {
		t.Fatalf("view = %+v", v)
	}
}

func TestContextWindowSettingCapsTheModelsWindow(t *testing.T) {
	for _, tc := range []struct{ model, setting, want int }{
		{1000000, 400000, 400000},
		{200000, 400000, 200000},
		{1000000, 0, 1000000},
		{0, 400000, 400000},
	} {
		t.Setenv("NEOHARNESS_HOME", t.TempDir())
		f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
			return agent.Result{Text: "ok", Context: 1000, ContextWindow: tc.model}
		}}
		h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }, MCPPort: 4242,
			Agents: map[string]Defaults{"claude": {ContextWindow: tc.setting}}, Agent: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		pinned(t, h, "demo")
		_ = h.Send("demo", protocol.User, firstSession, "hi")
		stateIs(t, h, "demo", firstSession, protocol.StateIdle)
		if got := view(t, h, "demo", firstSession).ContextWindow; got != tc.want {
			t.Errorf("model %d, setting %d: window %d, want %d", tc.model, tc.setting, got, tc.want)
		}
		h.Close()
	}
}

func TestSavedContextUsesTheConfiguredWindowBeforeTheNextTurn(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{script: func(_ context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "Reply with only the summary") {
			return agent.Result{Text: "SUMMARY"}
		}
		return agent.Result{Text: "ok", Context: 360000, ContextWindow: 1050000}
	}}
	cfg := Config{
		Factory:     func(string, entities.Workspace, entities.Session) agent.Agent { return f },
		Agent:       "opencode",
		AutoCompact: 90,
	}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "first"); err != nil {
		h.Close()
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	h.Close()

	cfg.Agents = map[string]Defaults{"opencode": {ContextWindow: 400000}}
	h, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	demo := onlyProject(t, h)
	t.Cleanup(h.Close)
	if got := view(t, h, demo, firstSession); got.Context != 360000 || got.ContextWindow != 400000 {
		t.Fatalf("restored context = %d/%d, want 360000/400000", got.Context, got.ContextWindow)
	}
	if err := h.Send(demo, protocol.User, firstSession, "second"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, demo, firstSession, protocol.StateIdle)
	reqs := f.requests()
	if len(reqs) != 3 || !strings.Contains(reqs[1].Prompt, "Reply with only the summary") {
		t.Fatalf("want the 90%% budget to trigger compaction before the next message; got %d turns", len(reqs))
	}
}

func TestTheSummarySaysWhenTheWorkspaceWasLastUsed(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	before := time.Now().UTC()
	if err := h.PluginJournal(protocol.PluginTarget{Project: "demo", Session: firstSession}, "picked a phase"); err != nil {
		t.Fatal(err)
	}
	for _, s := range h.Workspaces() {
		if s.Name == "demo" && s.LastUsed.Before(before) {
			t.Fatalf("summary = %+v; the workspace was used just now", s)
		}
	}
}

func TestCompletionsSearchAFolderWithManyFiles(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	var queries []string
	h, err := New(Config{
		Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return &fake{} },
		Files: func(ctx context.Context, l protocol.Location, query string) ([]string, bool, error) {
			queries = append(queries, query)
			if query == "" {
				return nil, true, nil
			}
			return []string{"internal/tui/mouse.go"}, false, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	c, _ := h.Completions("demo", firstSession, "")
	if !c.Many || len(c.Files) != 0 {
		t.Fatalf("with no query: %+v", c)
	}
	c, _ = h.Completions("demo", firstSession, "mouse")
	if !c.Many || c.Query != "mouse" || strings.Join(c.Files, " ") != "internal/tui/mouse.go" {
		t.Fatalf("with a query: %+v", c)
	}
	if strings.Join(queries, ",") != ",mouse" {
		t.Errorf("queries = %q; the list is asked once, then each search", queries)
	}
}

func TestUnqueueAndStop(t *testing.T) {
	f := &fake{}
	gate := make(chan struct{})
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-gate:
			return agent.Result{Text: "ok"}
		case <-ctx.Done():
			return agent.Result{ExitCode: -1}
		}
	}
	h := newServer(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "long task")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	_ = h.Send("demo", protocol.User, firstSession, "never mind")
	pending := view(t, h, "demo", firstSession).Pending
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	if err := h.Unqueue("demo", firstSession, pending[0].At); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", firstSession); len(v.Pending) != 0 || v.Queued != 0 {
		t.Fatalf("after unqueue: pending %+v, queued %d", v.Pending, v.Queued)
	}

	if err := h.Stop("demo", firstSession); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if n := len(f.requests()); n != 1 {
		t.Fatalf("%d turns; a stopped turn's message must not go again", n)
	}
	if err := h.Stop("demo", firstSession); err == nil {
		t.Error("Stop with nothing running should say so")
	}
}

// A stop means stop: what you queued behind the turn waits for you.
// takeBackRun starts a turn on "long task" that runs until stopped; started
// says whether the agent gets to work on it first.
func takeBackRun(t *testing.T, started bool) (*Server, *fake) {
	t.Helper()
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if !strings.Contains(req.Prompt, "long task") {
			return agent.Result{Text: "ok"}
		}
		if started {
			req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "on it"})
		}
		<-ctx.Done()
		return agent.Result{ExitCode: -1}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "long task")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	if started {
		eventually(t, "the agent to start", func() bool {
			evs, _ := h.Events("demo", firstSession, 50)
			return slices.ContainsFunc(evs, func(e protocol.Event) bool { return e.Kind == protocol.EventText })
		})
	}
	if err := h.TakeBack("demo", firstSession); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	evs, _ := h.Events("demo", firstSession, 50)
	if !slices.ContainsFunc(evs, func(e protocol.Event) bool { return e.Kind == protocol.EventTakeBack && e.Text == "long task" }) {
		t.Fatalf("the transcript must say the message was taken back: %+v", evs)
	}
	return h, f
}

func TestTakeBackBeforeTheAgentStartedTellsItNothing(t *testing.T) {
	h, f := takeBackRun(t, false)
	_ = h.Send("demo", protocol.User, firstSession, "short task")
	eventually(t, "the next turn", func() bool { return len(f.requests()) == 2 })
	if p := f.requests()[1].Prompt; strings.Contains(p, "long task") {
		t.Fatalf("the agent never saw it, so nothing to take back: %q", p)
	}
}

func TestTakeBackAfterTheAgentStartedTellsItWithTheNextMessage(t *testing.T) {
	h, f := takeBackRun(t, true)
	_ = h.Send("demo", protocol.User, firstSession, "short task")
	eventually(t, "the next turn", func() bool { return len(f.requests()) == 2 })
	if p := f.requests()[1].Prompt; !strings.Contains(p, "took back") || !strings.Contains(p, "long task") || !strings.Contains(p, "short task") {
		t.Fatalf("prompt = %q", p)
	}
}

func TestStopHoldsTheQueue(t *testing.T) {
	f := &fake{}
	gate := make(chan struct{})
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-gate:
			return agent.Result{Text: "ok"}
		case <-ctx.Done():
			return agent.Result{ExitCode: -1}
		}
	}
	h := newServer(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "long task")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	_ = h.Send("demo", protocol.User, firstSession, "next one")
	if err := h.Stop("demo", firstSession); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if v := view(t, h, "demo", firstSession); v.Waiting != "paused" || len(v.Pending) != 1 {
		t.Fatalf("after stop: waiting %q, pending %+v", v.Waiting, v.Pending)
	}
	if n := len(f.requests()); n != 1 {
		t.Fatalf("%d turns; the queued message must wait", n)
	}

	// A wake-up does not start it again; <CR> on the queued one does.
	serverMessage(h, wakeFrom, "fyi")
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if err := h.SendNow("demo", firstSession, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the queued message to go", func() bool { return len(f.requests()) == 2 })
	if p := f.requests()[1].Prompt; !strings.Contains(p, "next one") || !strings.Contains(p, "fyi") {
		t.Fatalf("prompt = %q", p)
	}
}

// Taking back the last queued message leaves nothing to wait for.
func TestUnqueueAfterStopEndsThePause(t *testing.T) {
	f := &fake{}
	gate := make(chan struct{})
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-gate:
			return agent.Result{Text: "ok"}
		case <-ctx.Done():
			return agent.Result{ExitCode: -1}
		}
	}
	h := newServer(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "long task")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	_ = h.Send("demo", protocol.User, firstSession, "next one")
	_ = h.Stop("demo", firstSession)
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if err := h.Unqueue("demo", firstSession, view(t, h, "demo", firstSession).Pending[0].At); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
}

func TestWakeMeStartsATurn(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.WakeMe("demo", firstSession, time.Hour, "first"); err != nil {
		t.Fatal(err)
	}
	if err := h.WakeMe("demo", firstSession, 0, ""); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", firstSession); !v.WakeAt.IsZero() {
		t.Fatalf("0 should cancel the wake-up; WakeAt %v", v.WakeAt)
	}
	if err := h.WakeMe("demo", firstSession, 2*MaxWake, ""); err == nil {
		t.Error("a wake-up past MaxWake should fail")
	}

	_ = h.WakeMe("demo", firstSession, time.Hour, "old note")
	_ = h.WakeMe("demo", firstSession, 50*time.Millisecond, "check the benchmark")
	if v := view(t, h, "demo", firstSession); v.WakeAt.IsZero() {
		t.Fatal("the view should say when the session wakes")
	}
	eventually(t, "the wake-up turn", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	p := f.requests()[0].Prompt
	if !strings.Contains(p, "Message from neoharness:\nYou asked to be woken now: check the benchmark") || strings.Contains(p, "old note") {
		t.Fatalf("wake-up prompt = %q", p)
	}
	if v := view(t, h, "demo", firstSession); !v.WakeAt.IsZero() {
		t.Error("a wake-up that came should be gone")
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(f.requests()); n != 1 {
		t.Errorf("%d turns; the replaced wake-up must not fire", n)
	}
}

func TestAWakeUpOutlivesARestart(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{}
	cfg := Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	_ = h.WakeMe("demo", firstSession, 100*time.Millisecond, "after the restart")
	h.Close()
	time.Sleep(150 * time.Millisecond)

	h2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h2.Close)
	eventually(t, "the wake-up after the restart", func() bool {
		rs := f.requests()
		return len(rs) == 1 && strings.Contains(rs[0].Prompt, "after the restart")
	})
}

// TestAWakeUpComesAfterTheComputerSleeps: Go timers stop while macOS sleeps,
// but the wall clock goes on, so a wake-up whose time passed during sleep
// must come soon after, not as late as the sleep was long.
func TestAWakeUpComesAfterTheComputerSleeps(t *testing.T) {
	defer func(d time.Duration, c func() time.Time) { wakeCheck, wallClock = d, c }(wakeCheck, wallClock)
	wakeCheck = 20 * time.Millisecond
	f := &fake{}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.WakeMe("demo", firstSession, time.Hour, "after the sleep")
	h.mu.Lock()
	wallClock = func() time.Time { return time.Now().Add(time.Hour) }
	h.mu.Unlock()
	eventually(t, "the wake-up after the sleep", func() bool {
		rs := f.requests()
		return len(rs) == 1 && strings.Contains(rs[0].Prompt, "after the sleep")
	})
	if v := view(t, h, "demo", firstSession); !v.WakeAt.IsZero() {
		t.Error("a wake-up that came should be gone")
	}
}

// TestARestartedSessionGetsTheCurrentPrompt: a session lives for long, so
// after a restart it continues its conversation with the prompt as it is
// now, here changed by a plugin.
func TestARestartedSessionGetsTheCurrentPrompt(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{}
	cfg := Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	h.SetPluginPrompts([]string{"Keep a task list."})
	_ = h.OpenSession("demo", protocol.User, "api", "hello")
	eventually(t, "the first turn", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", "api", protocol.StateIdle)
	h.Close()

	h2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	demo := onlyProject(t, h2)
	t.Cleanup(h2.Close)
	_ = h2.Send(demo, protocol.User, "api", "again")
	eventually(t, "the turn after the restart", func() bool { return len(f.requests()) == 2 })
	first, second := f.requests()[0], f.requests()[1]
	if !second.Resume || second.Conversation != first.Conversation {
		t.Fatalf("the restarted session must continue its conversation: %+v / %+v", first, second)
	}
	if second.SystemPrompt == first.SystemPrompt || strings.Contains(second.SystemPrompt, "task list") {
		t.Errorf("the restarted session got the old prompt: %q", second.SystemPrompt)
	}
}

func TestTurnContextRunsOutsideTheServerLockAndSkipsCompaction(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	// The prompt has the folder's name, not the id.
	if err := h.CreateWorkspace("demo", mkdir(t, t.TempDir(), "shop")); err != nil {
		t.Fatal(err)
	}
	h.SetPluginPrompts([]string{"files: {{data_dir}} ({{workspace}}/{{name}})"})
	h.SetTurnContext(func(_ context.Context, target protocol.PluginTarget) []string {
		current := h.PluginContext(target)
		return []string{"context for " + current.Session}
	})
	if err := h.Send("demo", protocol.User, firstSession, "hello"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn with context", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	req := f.requests()[0]
	if !strings.HasPrefix(req.Prompt, "context for "+firstSession+"\n\n---\n\nhello") {
		t.Fatalf("prompt: %q", req.Prompt)
	}
	if !strings.Contains(req.SystemPrompt, "files: "+store.Dir("demo")+" (shop/"+firstSession+")") {
		t.Fatalf("system prompt did not fill the data folder and session name: %q", req.SystemPrompt)
	}
	if err := h.Send("demo", protocol.User, firstSession, "/compact"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the compact turn", func() bool { return len(f.requests()) == 2 })
	if got := f.requests()[1].Prompt; strings.Contains(got, "context for ") {
		t.Fatalf("compaction got context: %q", got)
	}
}

func TestStopCancelsTurnContextBeforeTheAgentStarts(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	pinned(t, h, "demo")
	started := make(chan struct{})
	stopped := make(chan error, 1)
	h.SetTurnContext(func(ctx context.Context, _ protocol.PluginTarget) []string {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return nil
	})
	if err := h.Send("demo", protocol.User, firstSession, "do not run"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("context callback did not start")
	}
	if err := h.Stop("demo", firstSession); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != context.Canceled {
		t.Fatalf("context ended with %v", err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if len(f.requests()) != 0 {
		t.Fatal("stopped turn started the agent")
	}
}

// TestYourMessageReopensAResolvedSession: writing to a resolved session means
// you want it back; another session's message does not.
func TestYourMessageReopensAResolvedSession(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "docs", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	if err := h.Resolve("demo", firstSession, "docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", protocol.User, "docs", "one more thing"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	if reqs := f.requests(); !strings.Contains(reqs[len(reqs)-1].Prompt, "one more thing") {
		t.Fatalf("last prompt = %q, want your message to run", reqs[len(reqs)-1].Prompt)
	}

	if err := h.Resolve("demo", firstSession, "docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", firstSession, "docs", "and the tests"); err == nil {
		t.Fatal("another session's message reopened it")
	}
	stateIs(t, h, "demo", "docs", protocol.StateResolved)
}

func TestCostAddsUpTurnsBySessionModelDayAndWorkspace(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		switch req.Prompt {
		case "big":
			return agent.Result{Text: "ok", Model: "model-a", Cost: 2}
		case "fails":
			// A failed turn was still paid for.
			return agent.Result{Text: "boom", Model: "model-b", Cost: 0.25, ExitCode: 1}
		}
		return agent.Result{Text: "ok", Model: "model-b", Cost: 0.5}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	pinned(t, h, "other")
	for _, s := range []struct{ ws, prompt string }{{"demo", "big"}, {"demo", "small"}, {"demo", "fails"}, {"other", "small"}} {
		if err := h.Send(s.ws, protocol.User, firstSession, s.prompt); err != nil {
			t.Fatal(err)
		}
		want := protocol.StateIdle
		if s.prompt == "fails" {
			want = protocol.StateFailed
		}
		stateIs(t, h, s.ws, firstSession, want)
	}
	sp, err := h.Cost("demo")
	if err != nil {
		t.Fatal(err)
	}
	if sp.Total != 2.75 || sp.Today != 2.75 || len(sp.Days) != 14 || sp.Days[13].Turns != 3 {
		t.Fatalf("total %v today %v days %+v", sp.Total, sp.Today, sp.Days)
	}
	if len(sp.Sessions) != 1 || sp.Sessions[0].Name != firstSession || sp.Sessions[0].Turns != 3 {
		t.Fatalf("sessions = %+v", sp.Sessions)
	}
	if len(sp.Models) != 2 || sp.Models[0].Name != "model-a" || sp.Models[1].Cost != 0.75 {
		t.Fatalf("models = %+v", sp.Models)
	}
	if len(sp.Top) != 3 || sp.Top[0].Cost != 2 || sp.Top[0].Workspace != "demo" || len(sp.Workspaces) != 0 {
		t.Fatalf("top = %+v, workspaces = %+v", sp.Top, sp.Workspaces)
	}
	all, _ := h.Cost("")
	if all.Total != 3.25 || len(all.Workspaces) != 2 || all.Workspaces[0].Name != "demo" || all.Workspaces[1].Cost != 0.5 {
		t.Fatalf("all = %+v", all)
	}
	if _, err := h.Cost("nope"); err == nil {
		t.Fatal("an unknown workspace should fail")
	}
}

// "Always" on a call with no scope, such as a chained command, allows it once
// but stores no rule: a rule would let `rm -rf ~` through after
// `rm -rf build && make`.
func TestAlwaysWithNoScopeStoresNoRule(t *testing.T) {
	results := make(chan bool, 2)
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, q := range []agent.Permission{
			{Tool: "Bash", Detail: "rm -rf build && make"},
			{Tool: "Bash", Detail: "rm -rf ~"},
		} {
			ok, _ := h.Permission(ctx, "demo", firstSession, q)
			results <- ok
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "rebuild")

	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if err := h.Answer("demo", firstSession, "", protocol.Always, ""); err != nil {
		t.Fatal(err)
	}
	if !<-results {
		t.Fatal("the chained command was denied")
	}
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if v := view(t, h, "demo", firstSession); v.Permission == nil || v.Permission.Detail != "rm -rf ~" {
		t.Fatalf("permission = %+v, want a card for rm -rf ~", v.Permission)
	}
	if err := h.Answer("demo", firstSession, "", protocol.Deny, ""); err != nil {
		t.Fatal(err)
	}
	<-results
}

func TestAFailedTurnKeepsNoReply(t *testing.T) {
	f := &fake{script: func(context.Context, agent.Request) agent.Result {
		return agent.Result{Text: "half", ExitCode: 1, Stderr: "panic\nfake: crashed on purpose"}
	}}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "try")
	stateIs(t, h, "demo", firstSession, protocol.StateFailed)
	if v := view(t, h, "demo", firstSession); v.Reply != "" {
		t.Fatalf("reply of a failed turn = %q", v.Reply)
	}
}

// TestTheSessionsPaneShowsTheStartOfTheLastReply: with no progress lines, a
// session's row says what its last turn came to.
func TestTheSessionsPaneShowsTheStartOfTheLastReply(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		return agent.Result{Text: "All tests pass.\n\nDetails below."}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "cache", "add a cache"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "cache", protocol.StateIdle)
	if v := view(t, h, "demo", "cache"); v.Reply != "All tests pass. Details below." {
		t.Fatalf("reply = %q", v.Reply)
	}
}

func workspaceView(t *testing.T, h *Server, name string) protocol.WorkspaceView {
	t.Helper()
	for _, v := range h.Workspaces() {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no workspace %s", name)
	return protocol.WorkspaceView{}
}

// serverMessage queues a message from the server itself for the first session of
// "demo", as a wake-up does.
func serverMessage(h *Server, from, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws := h.workspaces["demo"]
	h.enqueue(ws, ws.sessions[firstSession], from, text)
}

var (
	pngImage = []byte("\x89PNG\r\n\x1a\none")
	gifImage = []byte("GIF89atwo")
)

// TestImagesGoWithTheMessage: each message numbers its own images; a turn
// that reads two of them must not show the agent two `[image 1]`s.
func TestImagesGoWithTheMessage(t *testing.T) {
	gate := make(chan struct{}, 2)
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		<-gate
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "start"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	if err := h.Send("demo", protocol.User, firstSession, "see [image 1]", pngImage); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", protocol.User, firstSession, "and [image 1]", gifImage); err != nil {
		t.Fatal(err)
	}
	if p := view(t, h, "demo", firstSession).Pending; len(p) != 2 || p[0].Text != "see [image 1]" {
		t.Fatalf("pending = %+v, want the messages as the person wrote them", p)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	eventually(t, "the second turn", func() bool { return len(f.requests()) == 2 })
	req := f.requests()[1]
	if len(req.Images) != 2 || req.Images[0].Type != "image/png" || string(req.Images[1].Data) != string(gifImage) {
		t.Fatalf("images = %+v, want the png then the gif", req.Images)
	}
	if !strings.Contains(req.Prompt, "see [image 1]") || !strings.Contains(req.Prompt, "and [image 2]") {
		t.Errorf("prompt = %q, want the second message's image as [image 2]", req.Prompt)
	}
}

func TestImagesAreChecked(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	for what, send := range map[string]func() error{
		"not an image": func() error { return h.Send("demo", protocol.User, firstSession, "x", []byte("<svg/>")) },
		"too many": func() error {
			return h.Send("demo", protocol.User, firstSession, "x", slices.Repeat([][]byte{pngImage}, protocol.MaxImages+1)...)
		},
		"with a command": func() error { return h.Send("demo", protocol.User, firstSession, "/model big", pngImage) },
		"from an agent":  func() error { return h.Send("demo", firstSession, "api", "x", pngImage) },
	} {
		if err := send(); err == nil {
			t.Errorf("%s: want an error", what)
		}
	}
	if err := h.Send("demo", protocol.User, firstSession, "", pngImage); err != nil {
		t.Errorf("an image alone is a message: %v", err)
	}
}

func TestAutoCompactBeforeTheNextTurn(t *testing.T) {
	f := &fake{}
	summary := "SUMMARY"
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "Reply with only the summary") {
			return agent.Result{Text: summary, Context: 100, ContextWindow: 1000}
		}
		return agent.Result{Text: "ok", Context: 950, ContextWindow: 1000}
	}
	h := newServer(t, f)
	h.cfg.AutoCompact = 90
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "docs", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	if n := len(f.requests()); n != 1 {
		t.Fatalf("a session with nothing to do should not compact: %d turns", n)
	}
	if err := h.Send("demo", firstSession, "docs", "more work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	r := f.requests()
	if len(r) != 3 || !strings.Contains(r[1].Prompt, "Reply with only the summary") {
		t.Fatalf("want the summary turn before the message: %d turns", len(r))
	}
	if !strings.Contains(r[2].Prompt, "SUMMARY") || !strings.HasSuffix(r[2].Prompt, "more work") {
		t.Fatalf("the message should start the compacted session: %q", r[2].Prompt)
	}
	if evs, _ := h.Events("demo", "docs", 0); !slices.ContainsFunc(evs, func(e protocol.Event) bool {
		return e.Kind == protocol.EventNote && strings.Contains(e.Text, "95% full")
	}) {
		t.Fatal("a note should say the context was compacted")
	}

	// A summary that fails is tried once, not before every message.
	summary = ""
	for _, text := range []string{"again", "and again"} {
		if err := h.Send("demo", firstSession, "docs", text); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", "docs", protocol.StateIdle)
	}
	if n := len(f.requests()); n != 6 {
		t.Fatalf("turns = %d, want one failed summary and two messages", n)
	}

	// :setlocal auto_compact=0 turns it off here.
	if err := h.SetLocal("demo", "auto_compact", "0"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetLocal("demo", "auto_compact", "101"); err == nil {
		t.Error("auto_compact past 100 should fail")
	}
	summary = "SUMMARY"
	_ = h.Send("demo", protocol.User, "docs", "/compact")
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	_ = h.Send("demo", firstSession, "docs", "one")
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	_ = h.Send("demo", firstSession, "docs", "two")
	stateIs(t, h, "demo", "docs", protocol.StateIdle)
	if n := len(f.requests()); n != 9 {
		t.Fatalf("turns = %d, want no compact with auto_compact=0", n)
	}
}

func TestTextwidthComesFromTheConfigAndSetlocal(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return &fake{} }, TextWidth: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	tw := func() int { return h.Workspaces()[0].TextWidth }
	if tw() != 100 {
		t.Fatalf("textwidth = %d, want the config's 100", tw())
	}
	if err := h.SetLocal("demo", "textwidth", "0"); err != nil {
		t.Fatal(err)
	}
	if tw() != 0 {
		t.Fatalf("textwidth = %d, want 0 after :setlocal textwidth=0", tw())
	}
	if err := h.SetLocal("demo", "textwidth", "-1"); err == nil {
		t.Error("a negative textwidth should fail")
	}
	if err := h.SetLocal("demo", "textwidth", ""); err != nil || tw() != 100 {
		t.Fatalf("textwidth& = %d, %v; want the config's 100", tw(), err)
	}
}

// TestARecapStaysWithTheSession: a session's recap shows in its view and
// a restart keeps it, so the person reads it when they come back.
func TestARecapStaysWithTheSession(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	pinned(t, h, "demo")
	e := testPlugins(t, h, `neoharness.use("recap")`)
	if err := toolRecap(e, firstSession, "  Cache added;\n tests pass.  "); err != nil {
		t.Fatal(err)
	}
	v := view(t, h, "demo", firstSession)
	if got := string(v.Plugins["recap"]["text"]); got != `"Cache added; tests pass."` {
		t.Fatalf("recap = %s", got)
	}
	h2, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }, MCPPort: 4242})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	demo := onlyProject(t, h2)
	if v := view(t, h2, demo, firstSession); string(v.Plugins["recap"]["text"]) != `"Cache added; tests pass."` {
		t.Fatalf("recap after restart = %v", v.Plugins)
	}
}

func testPlugins(t *testing.T, h *Server, config string) *lua.Engine {
	t.Helper()
	e, err := lua.New(h, slog.New(slog.NewTextHandler(t.Output(), nil)), "", lua.Source{Name: "plugins.lua", Text: config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

func toolRecap(e *lua.Engine, name, text string) error {
	_, err := e.CallTool(context.Background(), protocol.PluginTarget{Project: "demo", Session: name},
		"recap", map[string]any{"text": text})
	return err
}

func TestTodoEventsKeepTheSessionsTodoList(t *testing.T) {
	turns := [][]agent.Event{
		{
			{Kind: agent.KindTodo, ID: "1", Text: "Write the parser", State: agent.TodoPending},
			{Kind: agent.KindTodo, ID: "2", Text: "Add tests", State: agent.TodoPending},
			{Kind: agent.KindTodo, ID: "1", State: agent.TodoActive},
		},
		{
			{Kind: agent.KindTodo, ID: "1", Text: "Write the lexer", State: agent.TodoDone},
			{Kind: agent.KindTodo, ID: "2", State: agent.TodoRemoved},
			{Kind: agent.KindTodo, ID: "3", Text: "Ship it", State: agent.TodoPending},
			{Kind: agent.KindTodo, ID: "7", State: agent.TodoDone},
		},
		{
			{Kind: agent.KindTodo, ID: "3", State: agent.TodoDone},
		},
		{
			{Kind: agent.KindTodo, ID: "8", Text: "Plan the release", State: agent.TodoPending},
		},
	}
	f := &fake{}
	n := 0
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, e := range turns[n] {
			req.OnEvent(e)
		}
		n++
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	testFilePlugin(t, h, "../lua/builtin/optional/todo.lua")
	type todo struct{ ID, Text, State string }
	todos := func() []todo {
		var items []todo
		_ = json.Unmarshal(view(t, h, "demo", firstSession).Plugins["todo"]["list"], &items)
		return items
	}

	if err := h.Send("demo", protocol.User, firstSession, "plan"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	want := []todo{{ID: "1", Text: "Write the parser", State: agent.TodoActive}, {ID: "2", Text: "Add tests", State: agent.TodoPending}}
	eventually(t, "first task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", protocol.User, firstSession, "go on"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	want = []todo{{ID: "1", Text: "Write the lexer", State: agent.TodoDone}, {ID: "3", Text: "Ship it", State: agent.TodoPending}}
	eventually(t, "second task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("an update to an item it never saw must not add it: todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", protocol.User, firstSession, "finish"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	want = []todo{{ID: "1", Text: "Write the lexer", State: agent.TodoDone}, {ID: "3", Text: "Ship it", State: agent.TodoDone}}
	eventually(t, "finished task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("a done list stays: todos = %+v, want %+v", got, want)
	}
	eventually(t, "completed task in the journal", func() bool {
		entries, err := h.Journal("demo", 100)
		return err == nil && slices.ContainsFunc(entries, func(entry protocol.JournalEntry) bool {
			return entry.Session == firstSession && entry.Kind == protocol.JournalPlugin && entry.Text == "done: Ship it"
		})
	})

	if err := h.Send("demo", protocol.User, firstSession, "next"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	want = []todo{{ID: "8", Text: "Plan the release", State: agent.TodoPending}}
	eventually(t, "next task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("a new item after a done list starts a new list: todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", protocol.User, firstSession, "/clear"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the todo list to go with the conversation", func() bool { return len(todos()) == 0 })
}

func TestTodosOffKeepsNoTodoList(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindTodo, ID: "1", Text: "Write the parser", State: agent.TodoPending})
		return agent.Result{Text: "ok"}
	}
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "plan"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if got := view(t, h, "demo", firstSession).Plugins["todo"]; len(got) != 0 {
		t.Fatalf("todos = %+v, want none", got)
	}
}

// newsScript is a session that does what its message asks: talk, recap,
// fail, or run tools without a recap.
func newsScript(e **lua.Engine) func(ctx context.Context, req agent.Request) agent.Result {
	return func(ctx context.Context, req agent.Request) agent.Result {
		name := ""
		if _, rest, ok := strings.Cut(req.Prompt, "as "); ok {
			name = strings.Fields(rest)[0]
		}
		switch {
		case strings.Contains(req.Prompt, "please recap"):
			_ = toolRecap(*e, name, "Cache added")
			return agent.Result{Text: "Done.", Tools: 2}
		case strings.Contains(req.Prompt, "please fail"):
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed"}
		case strings.Contains(req.Prompt, "please run"):
			return agent.Result{Text: "Moved the store.", Tools: 3}
		}
		return agent.Result{Text: "Sure."}
	}
}

// TestTheJournalTellsWhatSessionsDid: replies and recaps are
// in the journal, a read changes nothing, and a new entry
// starts no turn.
func TestTheJournalTellsWhatSessionsDid(t *testing.T) {
	f := &fake{}
	var e *lua.Engine
	f.script = newsScript(&e)
	h := newServer(t, f)
	pinned(t, h, "demo")
	pinned(t, h, "other")
	e = testPlugins(t, h, `neoharness.use("recap")`)
	for _, c := range [][2]string{{"run", "please run as run"}, {"rec", "please recap as rec"}} {
		if err := h.OpenSession("demo", firstSession, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", c[0], protocol.StateIdle)
	}
	project := "demo"
	read := func(h *Server, n int) []string {
		es, err := h.Journal(project, n)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Session+" "+e.Kind+" "+e.Text)
		}
		return out
	}
	for _, want := range []string{"run turn Moved the store.", "rec plugin recap: Cache added"} {
		eventually(t, want, func() bool { return slices.Contains(read(h, 100), want) })
	}
	all := read(h, 100)
	if got := read(h, 2); !slices.Equal(got, all[len(all)-2:]) {
		t.Fatalf("the last two = %q of %q", got, all)
	}
	if es, err := h.Journal("other", 100); err != nil || len(es) != 0 {
		t.Fatalf("another workspace's journal = %+v, %v", es, err)
	}
	if n := len(f.requests()); n != 2 {
		t.Fatalf("%d turns, want the two asked for", n)
	}
	pin := h.workspaces[project].p.Pin
	h.Close()
	h2, err := New(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	project = entities.Workspace{Pin: pin}.ID()
	if got := read(h2, 100); !slices.Equal(got, all) {
		t.Fatalf("after a restart = %q\nwant %q", got, all)
	}
}

// bgFake starts background work in each turn. A follow waits for done, or
// for its stop, and then ends the turn the agent starts by itself.
func bgFake(done chan struct{}) *fake {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if !req.Follow {
			req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Bash", Detail: "go test ./..."})
			req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 1})
			req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "started"})
			return agent.Result{Text: "started", Tools: 1, Background: 1}
		}
		select {
		case <-ctx.Done():
			return agent.Result{Background: 1}
		case <-done:
		}
		req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 0})
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "the tests passed"})
		return agent.Result{Text: "the tests passed"}
	}
	return f
}

// TestBackgroundWorkOutlivesTheTurn: a turn that leaves work running is not
// done until the turn the agent starts when the work ends.
func TestBackgroundWorkOutlivesTheTurn(t *testing.T) {
	done := make(chan struct{})
	f := bgFake(done)
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", protocol.StateBackground)
	if v := view(t, h, "demo", "api"); v.Background != 1 {
		t.Fatalf("view %+v, want 1 in the background", v)
	}
	if s := h.Workspaces()[0]; s.Counts[protocol.StateBackground] != 1 {
		t.Errorf("workspace counts %v", s.Counts)
	}
	close(done)
	stateIs(t, h, "demo", "api", protocol.StateIdle)
	v := view(t, h, "demo", "api")
	if v.Background != 0 || v.Reply != "the tests passed" {
		t.Fatalf("view %+v, want a finished turn", v)
	}
	evs, _ := h.Events("demo", "api", 0)
	var got []string
	for _, e := range evs {
		if e.Kind == protocol.EventTurnEnd || e.Kind == protocol.EventText {
			got = append(got, fmt.Sprintf("%s:%s:%d", e.Kind, e.Text, e.Background))
		}
	}
	want := []string{"text:started:0", "turn::1", "text:the tests passed:0", "turn::0"}
	if !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
	if reqs := f.requests(); len(reqs) != 2 || !reqs[1].Follow || reqs[1].Conversation != reqs[0].Conversation || !reqs[1].Resume {
		t.Errorf("requests %+v, want the turn and a follow of its conversation", reqs)
	}
}

// TestBackgroundWorkStaysWithItsAgent: the work runs in the process of the
// agent that started it, so a new agent setting does not take the follow.
func TestBackgroundWorkStaysWithItsAgent(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	release, done := make(chan struct{}), make(chan struct{})
	old, other := bgFake(done), &fake{}
	script := old.script
	old.script = func(ctx context.Context, req agent.Request) agent.Result {
		if !req.Follow {
			<-release
		}
		return script(ctx, req)
	}
	cfg := Config{Agents: map[string]Defaults{"old": {}, "other": {}}, Agent: "old",
		Factory: func(name string, _ entities.Workspace, _ entities.Session) agent.Agent {
			if name == "old" {
				return old
			}
			return other
		}}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.Send("demo", protocol.User, firstSession, "run the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	cfg.Agent = "other"
	h.SetSettings(cfg)
	if v := h.Workspaces()[0]; v.Agent != "other" {
		t.Fatalf("agent = %q after the settings changed", v.Agent)
	}
	close(release)
	stateIs(t, h, "demo", firstSession, protocol.StateBackground)
	close(done)
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if reqs := old.requests(); len(reqs) != 2 || !reqs[1].Follow || len(other.requests()) != 0 {
		t.Fatalf("old agent got %+v, the other %+v; want the turn and its follow in the old one", reqs, other.requests())
	}
	_ = h.Send("demo", protocol.User, firstSession, "next")
	eventually(t, "the next turn in the other agent", func() bool { return len(other.requests()) == 1 })
}

// TestAMessageDuringBackgroundWorkRunsAtOnce: the agent takes a message
// while its work runs, so the message does not wait for the work.
func TestAMessageDuringBackgroundWorkRunsAtOnce(t *testing.T) {
	f := bgFake(make(chan struct{}))
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", protocol.StateBackground)
	if err := h.Send("demo", protocol.User, "api", "how is it going?"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message to run", func() bool {
		reqs := f.requests()
		return len(reqs) >= 3 && strings.Contains(reqs[2].Prompt, "how is it going?")
	})
	stateIs(t, h, "demo", "api", protocol.StateBackground)
	if reqs := f.requests(); len(reqs) != 4 || !reqs[1].Follow || reqs[2].Follow || !reqs[3].Follow {
		t.Errorf("requests %+v, want turn, follow, turn, follow", reqs)
	}
}

// TestTheEndOfBackgroundWorkIsNotIdle: between the end of the work and the
// turn the agent starts to read it, the session is not done.
func TestTheEndOfBackgroundWorkIsNotIdle(t *testing.T) {
	ended, turn := make(chan struct{}), make(chan struct{})
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if !req.Follow {
			req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 1})
			return agent.Result{Text: "started", Background: 1}
		}
		req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 0})
		close(ended)
		<-turn
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "done"})
		return agent.Result{Text: "done"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	<-ended
	if s := view(t, h, "demo", "api").State; s != protocol.StateBackground {
		t.Errorf("state %s once the work ended, want background until the agent's turn starts", s)
	}
	close(turn)
	stateIs(t, h, "demo", "api", protocol.StateIdle)
}

// TestASubagentsWorkIsItsOwn: a background subagent's progress and messages
// do not start a turn of its session, they keep their parent in the
// transcript, and the view counts the subagent while it runs.
func TestASubagentsWorkIsItsOwn(t *testing.T) {
	progressed, done := make(chan struct{}), make(chan struct{})
	sub := func(state, doing string) agent.Event {
		return agent.Event{Kind: agent.KindSubagent, ID: "a1", Subagent: &agent.Subagent{Name: "read the queue", State: state, Doing: doing, Background: true}}
	}
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if !req.Follow {
			req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Agent", ID: "a1", Detail: "read the queue"})
			req.OnEvent(sub(agent.SubagentRunning, ""))
			req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 1})
			req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "started"})
			return agent.Result{Text: "started", Tools: 1, Background: 1}
		}
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Read", ID: "r1", Parent: "a1", Detail: "queue.go"})
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Parent: "a1", Text: "the queue is a slice"})
		req.OnEvent(sub(agent.SubagentRunning, "Reading queue.go"))
		close(progressed)
		select {
		case <-ctx.Done():
			return agent.Result{Background: 1}
		case <-done:
		}
		req.OnEvent(sub(agent.SubagentDone, ""))
		req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 0})
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "all done"})
		return agent.Result{Text: "all done"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api", "read the queue"); err != nil {
		t.Fatal(err)
	}
	<-progressed
	stateIs(t, h, "demo", "api", protocol.StateBackground)
	if v := view(t, h, "demo", "api"); len(v.Subagents) != 1 || v.Subagents[0] != "a1" {
		t.Fatalf("view lists subagents %v, want a1", v.Subagents)
	}
	close(done)
	stateIs(t, h, "demo", "api", protocol.StateIdle)
	if v := view(t, h, "demo", "api"); len(v.Subagents) != 0 || v.Reply != "all done" {
		t.Fatalf("view %+v, want no subagent and the session's reply", v)
	}
	evs, _ := h.Events("demo", "api", 0)
	var got []string
	for _, e := range evs {
		switch e.Kind {
		case protocol.EventText, protocol.EventTool:
			got = append(got, fmt.Sprintf("%s:%s%s:%s", e.Kind, e.Text, e.Detail, e.Parent))
		case protocol.EventSubagent:
			if e.Subagent == nil || e.ID != "a1" {
				t.Fatalf("subagent event %+v", e)
			}
			got = append(got, "subagent:"+e.Subagent.State+":"+e.Subagent.Doing)
		}
	}
	want := []string{"tool:read the queue:", "subagent:running:", "text:started:",
		"tool:queue.go:a1", "text:the queue is a slice:a1", "subagent:running:Reading queue.go",
		"subagent:done:", "text:all done:"}
	if !slices.Equal(got, want) {
		t.Errorf("events\n%v\nwant\n%v", got, want)
	}
}

// TestAPermissionSaysWhichSubagentAsks: a subagent's tool call asks on its
// session's card, which names the subagent.
func TestAPermissionSaysWhichSubagentAsks(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindSubagent, ID: "a1", Subagent: &agent.Subagent{Name: "run the tests", State: agent.SubagentRunning}})
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Bash", ID: "c1", Parent: "a1", Detail: "go test ./..."})
		h.Permission(ctx, "demo", firstSession, agent.Permission{Tool: "Bash", Detail: "go test ./...", Call: "c1"})
		h.Permission(ctx, "demo", firstSession, agent.Permission{Tool: "Bash", Detail: "go vet ./...", Call: "own"})
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "test it")
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if v := view(t, h, "demo", firstSession); v.Permission == nil || v.Permission.From != "run the tests" {
		t.Fatalf("permission = %+v, want it from the subagent", v.Permission)
	}
	_ = h.Answer("demo", firstSession, "", protocol.Allow, "")
	eventually(t, "the session's own ask", func() bool {
		v := view(t, h, "demo", firstSession)
		return v.Permission != nil && v.Permission.Detail == "go vet ./..."
	})
	if v := view(t, h, "demo", firstSession); v.Permission.From != "" {
		t.Fatalf("the session's own ask names %q", v.Permission.From)
	}
	_ = h.Answer("demo", firstSession, "", protocol.Allow, "")
}

// TestWritingDuringASubagentKeepsItCounted: the person's message takes the
// session from the follow, but its subagents run on.
func TestWritingDuringASubagentKeepsItCounted(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case req.Follow:
			<-ctx.Done()
			return agent.Result{Background: 1}
		case strings.Contains(req.Prompt, "start"):
			req.OnEvent(agent.Event{Kind: agent.KindSubagent, ID: "a1", Subagent: &agent.Subagent{Name: "read", State: agent.SubagentRunning}})
			req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: 1})
		}
		return agent.Result{Text: "ok", Background: 1}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", protocol.User, firstSession, "start")
	stateIs(t, h, "demo", firstSession, protocol.StateBackground)
	_ = h.Send("demo", protocol.User, firstSession, "how is it going?")
	eventually(t, "the message to run", func() bool { return len(f.requests()) >= 3 })
	stateIs(t, h, "demo", firstSession, protocol.StateBackground)
	if v := view(t, h, "demo", firstSession); len(v.Subagents) != 1 {
		t.Fatalf("view lists subagents %v after the message, want one", v.Subagents)
	}
}

// A session says what can be done to it now, by the same rules the server
// acts on: a paused session waits, but nothing runs to stop.
func TestASessionSaysWhatCanBeDoneNow(t *testing.T) {
	f := &fake{}
	gate := make(chan struct{})
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		select {
		case <-gate:
			return agent.Result{Text: "ok"}
		case <-ctx.Done():
			return agent.Result{ExitCode: -1}
		}
	}
	h := newServer(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	if v := view(t, h, "demo", firstSession); v.Allows(protocol.CanStop) || v.Allows(protocol.CanTakeBack) {
		t.Fatalf("an idle session can %v", v.Can)
	}
	_ = h.Send("demo", protocol.User, firstSession, "long task")
	stateIs(t, h, "demo", firstSession, protocol.StateRunning)
	if v := view(t, h, "demo", firstSession); !v.Allows(protocol.CanStop) || !v.Allows(protocol.CanTakeBack) {
		t.Fatalf("a running turn can %v", v.Can)
	}
	_ = h.Send("demo", protocol.User, firstSession, "next one")
	if err := h.Stop("demo", firstSession); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", firstSession, protocol.StateWaiting)
	if v := view(t, h, "demo", firstSession); v.Allows(protocol.CanStop) {
		t.Fatalf("a paused session can %v", v.Can)
	}
	if err := h.Stop("demo", firstSession); err == nil {
		t.Fatal("a paused session stopped")
	}
}

func TestAFailedSaveIsSaidOnce(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	ch, stop := h.Subscribe()
	defer stop()
	// A folder in the transcript's place fails every write, for root too.
	if err := os.RemoveAll(filepath.Join(store.SessionDir("demo", firstSession), "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store.SessionDir("demo", firstSession), "events.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, effort := range []string{"low", "high"} {
		if err := h.Send("demo", protocol.User, firstSession, "/effort "+effort); err != nil {
			t.Fatal(err)
		}
	}
	notices := 0
	for len(ch) > 0 {
		if u := <-ch; u.Kind == protocol.UpdateNotice && u.Alert {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("two failed saves gave %d notices, want 1", notices)
	}
}
