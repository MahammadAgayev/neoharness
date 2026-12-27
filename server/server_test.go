package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/script"
	"github.com/MahammadAgayev/neoharness/server/workspace"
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

func newHub(t *testing.T, f *fake) *Server {
	t.Helper()
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }, MCPPort: 4242})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

// CreateWorkspace makes a workspace that has only a coordinator, as most
// tests of the turns use. pin is a folder.
func (h *Server) CreateWorkspace(name, pin string) error {
	h.mu.Lock()
	_, err := h.create(name, pin)
	h.mu.Unlock()
	if err != nil {
		return err
	}
	return h.OpenCoordinator(name)
}

func pinned(t *testing.T, h *Server, name string) {
	t.Helper()
	if err := h.CreateWorkspace(name, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func view(t *testing.T, h *Server, p, name string) model.SessionView {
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
	return model.SessionView{}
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

func stateIs(t *testing.T, h *Server, p, name string, s model.State) {
	t.Helper()
	eventually(t, name+" to be "+string(s), func() bool { return view(t, h, p, name).State == s })
}

func TestAProjectGetsOneCoordinatorOnDemand(t *testing.T) {
	h := newHub(t, &fake{})
	name := openFolder(t, h, t.TempDir())
	for range 2 {
		if err := h.OpenCoordinator(name); err != nil {
			t.Fatal(err)
		}
	}
	vs, _ := h.Sessions(name)
	if len(vs) != 2 || vs[0].Name != model.Coordinator || vs[0].Role != model.RoleCoordinator || vs[1].Name != firstSession {
		t.Fatalf("sessions = %+v", vs)
	}
}

func TestADeletedWorkspaceStaysHidden(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	h.Close()
	ws, _ := workspace.List()
	ws[0].Deleted = true
	if err := workspace.Save(ws[0]); err != nil {
		t.Fatal(err)
	}
	h2, err := New(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if len(h2.Workspaces()) != 0 {
		t.Fatal("a restart brought the deleted workspace back")
	}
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
	h := newHub(t, f)
	pinned(t, h, "demo")

	if err := h.Send("demo", model.User, model.Coordinator, "hello"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

	if err := h.Send("demo", model.User, model.Coordinator, "again"); err != nil {
		t.Fatal(err)
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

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
	if !strings.Contains(reqs[0].SystemPrompt, "You coordinate the") {
		t.Error("coordinator should get the coordinator prompt")
	}

	evs, _ := h.Events("demo", model.Coordinator, 0)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api-tests", "write tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api-tests", model.StateRunning)
	_ = h.Send("demo", "auth-refactor", "api-tests", "touching session.go?")
	_ = h.Send("demo", model.User, "api-tests", "also add a benchmark")
	if v := view(t, h, "demo", "api-tests"); v.Queued != 2 {
		t.Fatalf("queued = %d, want 2", v.Queued)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	stateIs(t, h, "demo", "api-tests", model.StateIdle)

	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d turns, want 2 (queued messages go in one turn)", len(reqs))
	}
	if reqs[0].Harness.URL == "" {
		t.Errorf("every turn reaches the harness: %+v", reqs[0])
	}
	if !strings.HasPrefix(reqs[0].Prompt, "Message from coordinator:\nwrite tests") {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "first")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	_ = h.Send("demo", model.User, model.Coordinator, "second")
	if v := view(t, h, "demo", model.Coordinator); len(v.Pending) != 1 || v.Pending[0].Text != "second" {
		t.Fatalf("pending = %+v, want the second message", v.Pending)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	evs, _ := h.Events("demo", model.Coordinator, 0)
	var got []string
	for _, e := range evs {
		if e.Kind == model.EventMessage || e.Kind == model.EventText {
			got = append(got, e.Text)
		}
	}
	if want := "first reply second reply"; strings.Join(got, " ") != want {
		t.Errorf("transcript = %q, want %q: a queued message comes after the reply it waited for", strings.Join(got, " "), want)
	}
	if v := view(t, h, "demo", model.Coordinator); len(v.Pending) != 0 {
		t.Errorf("pending after the turn = %+v", v.Pending)
	}
}

// TestCoordinatorTurnsStartWithTheBoard: the coordinator sees every open
// session at the start of each turn, so it manages without asking for the
// status. A session that ended a turn since its last turn adds the start of
// its reply.
func TestCoordinatorTurnsStartWithTheBoard(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	for _, n := range []string{"lint", "docs"} {
		if err := h.OpenSession("demo", model.Coordinator, n, "work"); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", n, model.StateIdle)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "lint done")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	_ = h.Send("demo", model.User, model.Coordinator, "status?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

	var coord []string
	for _, r := range f.requests() {
		if strings.Contains(r.Prompt, "lint done") || strings.Contains(r.Prompt, "status?") {
			coord = append(coord, r.Prompt)
		}
	}
	if len(coord) != 2 {
		t.Fatalf("%d coordinator turns, want 2", len(coord))
	}
	// Turns that only talked are no news.
	for _, c := range coord {
		if want := "Sessions:\n- docs: idle.\n- lint: idle.\n\n---\n\n"; !strings.HasPrefix(c, want) {
			t.Errorf("turn = %q, want it to start with %q", c, want)
		}
	}
}

// TestOnlyTheCoordinatorIsHarnessOnly: the coordinator manages, so it gets
// only the harness tools; sessions keep the agent's own.
func TestOnlyTheCoordinatorIsHarnessOnly(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "lint", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "lint", model.StateIdle)
	_ = h.Send("demo", model.User, model.Coordinator, "hi")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	var coord, session int
	for _, r := range f.requests() {
		switch coordinator := strings.Contains(r.SystemPrompt, "You coordinate the"); {
		case coordinator && r.HarnessOnly:
			coord++
		case !coordinator && !r.HarnessOnly:
			session++
		default:
			t.Errorf("coordinator %v, harness only %v", coordinator, r.HarnessOnly)
		}
	}
	if coord == 0 || session == 0 {
		t.Fatalf("%d coordinator and %d session turns", coord, session)
	}
}

func TestNamesAreChecked(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api-tests", ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api-tests", "coordinator", "Bad Name", "user"} {
		if err := h.OpenSession("demo", model.Coordinator, name, ""); err == nil {
			t.Errorf("OpenSession(%q) should fail", name)
		}
	}
	if err := h.Send("demo", model.User, "nobody", "hi"); err == nil {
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
	h := newHub(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, q := range []agent.Permission{
			{Tool: "Bash", Detail: "go test ./...", Scope: "go test"},
			{Tool: "Bash", Detail: "go test ./hub", Scope: "go test"},
			{Tool: "Bash", Detail: "go vet ./...", Scope: "go vet"},
		} {
			ok, msg := h.Permission(ctx, "demo", model.Coordinator, q)
			results <- outcome{ok, msg}
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "run tests")

	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	v := view(t, h, "demo", model.Coordinator)
	if v.Permission == nil || v.Permission.Tool != "Bash" || v.Permission.Detail != "go test ./..." || v.Permission.Scope != "go test" {
		t.Fatalf("permission = %+v", v.Permission)
	}
	if err := h.Answer("demo", model.Coordinator, v.Permission.ID, model.Always, ""); err != nil {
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
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if err := h.Answer("demo", model.Coordinator, "", model.Deny, "too risky"); err != nil {
		t.Fatal(err)
	}
	if r := <-results; r.ok || r.msg != "too risky" {
		t.Fatalf("deny = %+v", r)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
}

// A CLI that asks over its own protocol reaches the person through the
// request's Permit, with the same card and rules as the harness tool.
func TestRequestPermitAsksThePerson(t *testing.T) {
	results := make(chan bool, 2)
	f := &fake{}
	h := newHub(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for i := 0; i < 2; i++ {
			ok, _ := req.Permit(ctx, agent.Permission{Tool: "shell", Detail: "git push", Scope: "git push"})
			results <- ok
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "push")

	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	v := view(t, h, "demo", model.Coordinator)
	if v.Permission == nil || v.Permission.Tool != "shell" || v.Permission.Scope != "git push" {
		t.Fatalf("permission = %+v", v.Permission)
	}
	if err := h.Answer("demo", model.Coordinator, v.Permission.ID, model.Always, ""); err != nil {
		t.Fatal(err)
	}
	if !<-results || !<-results {
		t.Fatal("an allowed call, or one its rule covers, was denied")
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
}

// A CLI that makes its own conversation ids gets its id back on the next
// turn, with Resume.
func TestTheNextTurnResumesTheConversationTheAgentNamed(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindAssistantText, Text: "ok"})
		if req.Resume {
			return agent.Result{Text: "ok"}
		}
		return agent.Result{Text: "ok", Conversation: "ses_1"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "one")
	eventually(t, "the first turn", func() bool {
		return view(t, h, "demo", model.Coordinator).State == model.StateIdle && len(f.requests()) == 1
	})
	_ = h.Send("demo", model.User, model.Coordinator, "two")
	eventually(t, "the second turn", func() bool { return len(f.requests()) == 2 })
	if r := f.requests()[1]; r.Conversation != "ses_1" || !r.Resume {
		t.Fatalf("second turn: conversation %q, resume %v; want ses_1, true", r.Conversation, r.Resume)
	}
}

func TestPendingPermissionIsDeniedWhenTheTurnEnds(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	done := make(chan bool)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		go func() {
			ok, _ := h.Permission(context.Background(), "demo", model.Coordinator, agent.Permission{Tool: "Write", Detail: "x"})
			done <- ok
		}()
		eventually(t, "permission to be pending", func() bool { return view(t, h, "demo", model.Coordinator).Permission != nil })
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "go")
	if <-done {
		t.Fatal("a permission outliving its turn must be denied")
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", model.Coordinator, "docs", "write docs")
	stateIs(t, h, "demo", "docs", model.StateRunning)

	// Resolving a running session cancels its turn.
	if err := h.Resolve("demo", model.Coordinator, "docs"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateResolved)
	if err := h.Send("demo", "api", "docs", "more"); err == nil {
		t.Fatal("a resolved session must refuse another session's messages")
	}
	if err := h.Resolve("demo", model.User, model.Coordinator); err == nil {
		t.Fatal("the coordinator cannot be resolved")
	}

	if err := h.Reopen("demo", "docs"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	_ = h.Send("demo", model.User, "docs", "continue")
	gate <- struct{}{}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	reqs := f.requests()
	last := reqs[len(reqs)-1]
	if !last.Resume || last.Conversation != reqs[0].Conversation {
		t.Errorf("reopened session must resume its session: %+v", last)
	}
}

func TestLoopGuardPausesAgentPingPong(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	h.cfg.MaxAgentTurns = 3
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", model.User, "a", "")
	for i := range 4 {
		_ = h.Send("demo", "coordinator", "a", "ping")
		if i < 3 {
			stateIs(t, h, "demo", "a", model.StateIdle)
		}
	}
	stateIs(t, h, "demo", "a", model.StateWaiting)
	if v := view(t, h, "demo", "a"); v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("view = %+v", v)
	}
	if n := len(f.requests()); n != 3 {
		t.Fatalf("%d turns ran, want 3", n)
	}
	// The user writing lifts the pause and the queued message goes too.
	_ = h.Send("demo", model.User, "a", "carry on")
	stateIs(t, h, "demo", "a", model.StateIdle)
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
	factory := func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }
	h, err := New(Config{Factory: factory})
	if err != nil {
		t.Fatal(err)
	}
	_ = h.CreateWorkspace("demo", t.TempDir())
	_ = h.Send("demo", model.User, model.Coordinator, "work")
	eventually(t, "turn to start", func() bool { return len(f.requests()) == 1 })

	// Simulate a crash: the turn is on disk as in flight.
	ths, _ := workspace.Sessions("demo")
	if len(ths[0].InFlight) != 1 {
		t.Fatalf("in-flight not persisted: %+v", ths[0])
	}
	h2, err := New(Config{Factory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	evs, _ := h2.Events("demo", model.Coordinator, 1)
	if len(evs) != 1 || evs[0].Kind != model.EventError || !strings.Contains(evs[0].Text, "lost") {
		t.Fatalf("last event = %+v", evs)
	}
	if v := view(t, h2, "demo", model.Coordinator); v.State != model.StateIdle {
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
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "work")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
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
	h := newHub(t, &fake{})
	ch, stop := h.Subscribe()
	defer stop()
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "hi")
	var sawEvent, sawSession bool
	timeout := time.After(2 * time.Second)
	for !sawEvent || !sawSession {
		select {
		case u := <-ch:
			sawEvent = sawEvent || (u.Kind == model.UpdateEvent && u.Event.Kind == model.EventText)
			sawSession = sawSession || u.Kind == model.UpdateSession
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
		Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f },
		Files: func(ctx context.Context, l model.Location, query string) ([]string, bool, error) {
			lists++
			return []string{"main.go", "go.mod"}, false, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}

	c, err := h.Completions("demo", model.Coordinator, "")
	if err != nil {
		t.Fatal(err)
	}
	// The server's own commands are there before any turn.
	if strings.Join(c.Commands, " ") != "model effort clear compact" || c.CommandHelp["model"] == "" || strings.Join(c.Sessions, " ") != "api" || len(c.Files) != 2 {
		t.Fatalf("before any turn: %+v", c)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "hi"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn's commands", func() bool {
		c, _ := h.Completions("demo", model.Coordinator, "")
		return strings.Join(c.Commands, " ") == "simplify review model effort clear compact"
	})
	// api has had no turn, but stands in the same folder.
	c, _ = h.Completions("demo", "api", "")
	if strings.Join(c.Commands, " ") != "simplify review model effort clear compact" || strings.Join(c.Sessions, " ") != model.Coordinator {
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
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.User, "work", ""); err != nil {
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
	if got := view(t, h, "demo", "work"); got.State != model.StateIdle || got.Queued != 0 {
		t.Fatalf("a terminal command entered the chat queue: %+v", got)
	}
}

func TestComposeNotesSessionMentions(t *testing.T) {
	sessions := map[string]*session{"api": {}, model.Coordinator: {}}
	got := compose([]workspace.Message{{From: model.User, Text: "compare @api and @coordinator, not @api.go, @nope or a@api"}}, sessions, false)
	if strings.Count(got, "read_session") != 2 || !strings.Contains(got, "@api is the session api") || !strings.Contains(got, "@coordinator is the session") {
		t.Fatalf("prompt = %q", got)
	}
	if strings.Contains(got, "nope is the session") {
		t.Fatal("an unknown name got a note")
	}
	// The coordinator has no read_session: it asks the session.
	if got := compose([]workspace.Message{{From: model.User, Text: "what did @api find?"}}, sessions, true); strings.Contains(got, "read_session") || !strings.Contains(got, "send_message") {
		t.Fatalf("coordinator prompt = %q", got)
	}
}

func TestReadSessionNeedsATailAndFilters(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	for _, m := range []string{"first", "the token bug", "third"} {
		if err := h.Send("demo", model.User, model.Coordinator, m); err != nil {
			t.Fatal(err)
		}
	}
	// A queued message joins the transcript when its turn starts.
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if _, err := h.ReadSession("demo", model.Coordinator, 0, ""); err == nil {
		t.Fatal("tail 0 should fail")
	}
	if _, err := h.ReadSession("demo", model.Coordinator, MaxReadTail+1, ""); err == nil {
		t.Fatal("a tail over the limit should fail")
	}
	evs, err := h.ReadSession("demo", model.Coordinator, 5, "TOKEN")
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "read"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	evs, err := h.ReadSession("demo", model.Coordinator, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if e.Kind == model.EventToolDone {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.User, "api", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", model.StateRunning)
	ch, stop := h.Subscribe()
	defer stop()

	if err := h.Delete("demo", "api"); err != nil {
		t.Fatal(err)
	}
	<-ended
	h.Close()
	if _, err := os.Stat(workspace.SessionDir("demo", "api")); !os.IsNotExist(err) {
		t.Fatalf("the session folder is still there or came back: %v", err)
	}
	if vs, _ := h.Sessions("demo"); len(vs) != 1 {
		t.Fatalf("sessions = %+v", vs)
	}
	deleted := false
	for len(ch) > 0 {
		if u := <-ch; u.Kind == model.UpdateDeleted && u.Session == "api" {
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
		Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f },
		Branch:  func(context.Context, model.Location) (string, error) { return "main", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	for _, m := range []string{"one", "two"} {
		if err := h.Send("demo", model.User, model.Coordinator, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	}
	eventually(t, "both turns and the branch", func() bool {
		v := view(t, h, "demo", model.Coordinator)
		sp, _ := h.Cost("demo")
		return sp.Total == 1.0 && v.Context == 2000 && v.Branch == "main"
	})
	v := view(t, h, "demo", model.Coordinator)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	h.Send("demo", model.User, model.Coordinator, "remember pelican")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	if err := h.Send("demo", model.User, model.Coordinator, "/clear"); err == nil {
		t.Fatal("/clear during a turn should fail")
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

	if err := h.Send("demo", model.User, model.Coordinator, " /clear "); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", model.Coordinator); v.Context != 0 || v.Queued != 0 {
		t.Fatalf("after /clear: %+v", v)
	}
	h.Send("demo", model.User, model.Coordinator, "what word?")
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

	reqs := f.requests()
	if len(reqs) != 2 || reqs[1].Resume || reqs[1].Conversation == reqs[0].Conversation {
		t.Fatalf("the turn after /clear must start a new session: %+v", reqs)
	}
	if strings.Contains(reqs[1].Prompt, "/clear") {
		t.Fatal("/clear reached Claude")
	}
	evs, _ := h.Events("demo", model.Coordinator, 0)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, string(e.Kind))
	}
	if !strings.Contains(strings.Join(kinds, " "), "turn clear message") {
		t.Fatalf("events = %v", kinds)
	}
}

func TestModelAndEffortLastAcrossTurns(t *testing.T) {
	h := newHub(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "/effort huge"); err == nil {
		t.Fatal("an unknown effort should fail")
	}
	for _, m := range []string{"/model sonnet", "/effort high", "one", "two", "/model default", "three"} {
		if err := h.Send("demo", model.User, model.Coordinator, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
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
	h := newHub(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	notes := func() []string {
		evs, _ := h.Events("demo", model.Coordinator, 50)
		var out []string
		for _, e := range evs {
			if e.Kind == model.EventNote {
				out = append(out, e.Text)
			}
		}
		return out
	}
	for _, m := range []string{"/model", "/effort"} {
		n := len(notes())
		if err := h.Send("demo", model.User, model.Coordinator, m); err != nil {
			t.Fatal(err)
		}
		eventually(t, m+" note", func() bool { return len(notes()) == n+1 })
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if n := len(f.requests()); n != 0 {
		t.Fatalf("%d turns, want 0: a bare /model is not a message to the agent", n)
	}
	got := notes()
	if !strings.Contains(got[0], "/model <name>") || !strings.Contains(got[0], "big (model-a-1), small") || !strings.Contains(got[1], "next turn: low, high") {
		t.Fatalf("notes = %q", got)
	}
}

func TestChoicesListTheAgentsModelsAndWhatTheSessionHas(t *testing.T) {
	h := newHub(t, &fake{})
	f := &fake{}
	h.cfg.Factory = func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "/model big"); err != nil {
		t.Fatal(err)
	}
	c, err := h.Choices("demo", model.Coordinator)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "/compact"); err == nil {
		t.Fatal("/compact before any turn should fail")
	}
	for _, m := range []string{"remember pelican", "/compact the word", "what word?", "and now?"} {
		if err := h.Send("demo", model.User, model.Coordinator, m); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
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
			h := newHub(t, f)
			pinned(t, h, "demo")
			if err := h.Send("demo", model.User, model.Coordinator, "long task"); err != nil {
				t.Fatal(err)
			}
			stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
			if queued {
				if err := h.Send("demo", model.User, model.Coordinator, "stop, do this now"); err != nil {
					t.Fatal(err)
				}
				err = h.SendNow("demo", model.Coordinator, "")
			} else {
				err = h.SendNow("demo", model.Coordinator, "stop, do this now")
			}
			if err != nil {
				t.Fatal(err)
			}
			stateIs(t, h, "demo", model.Coordinator, model.StateIdle)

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
			evs, _ := h.Events("demo", model.Coordinator, 50)
			var kinds []string
			for _, e := range evs {
				if e.Kind == model.EventError {
					t.Errorf("an interrupt is not an error: %q", e.Text)
				}
				if e.Kind == model.EventNote {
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
		Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f },
		MCPPort: 4242,
		Shell: func(ctx context.Context, l model.Location, command string) (string, int, error) {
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
	if err := h.Send("demo", model.User, model.Coordinator, "!"); err == nil {
		t.Error("! alone should ask for a command")
	}
	if err := h.Send("demo", model.User, model.Coordinator, "!ls nope"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command to end", func() bool {
		evs, _ := h.Events("demo", model.Coordinator, 10)
		return len(evs) > 0 && evs[len(evs)-1].Kind == model.EventShell && evs[len(evs)-1].Text != ""
	})
	mu.Lock()
	if len(ran) != 1 || ran[0] != dir+" $ ls nope" {
		t.Fatalf("ran = %q", ran)
	}
	mu.Unlock()
	if n := len(f.requests()); n != 0 {
		t.Fatalf("! started %d turns", n)
	}
	evs, _ := h.Events("demo", model.Coordinator, 10)
	last := evs[len(evs)-1]
	if last.Exit != 2 || last.Detail != "ls nope" || evs[len(evs)-2].ID != last.ID {
		t.Fatalf("events = %+v", evs)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "why did it fail?"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	_ = h.Send("demo", model.User, model.Coordinator, "and now?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	reqs := f.requests()
	want := "<bash-input>ls nope</bash-input>\n<bash-stdout>no such file\n</bash-stdout>\n<bash-exit-code>2</bash-exit-code>\n\n---\n\nwhy did it fail?"
	if len(reqs) != 2 || reqs[0].Prompt != want {
		t.Fatalf("first prompt = %q", reqs[0].Prompt)
	}
	if strings.Contains(reqs[1].Prompt, "bash-input") {
		t.Error("the command went to Claude twice")
	}
}

func TestWriteArtifactVersionsAndLimits(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	ch, stop := h.Subscribe()
	defer stop()
	a, err := h.WriteArtifact("demo", model.Coordinator, "plan", "intro\n\n## The plan\n")
	if err != nil || a.Version != 1 || a.Title != "The plan" {
		t.Fatalf("first write = %+v, %v", a, err)
	}
	if a, _ = h.WriteArtifact("demo", model.Coordinator, "plan", "no heading"); a.Version != 2 || a.Title != "plan" {
		t.Fatalf("second write = %+v", a)
	}
	for _, bad := range []struct{ name, text string }{
		{"../x", "# x"}, {"plan", "  "}, {"big", strings.Repeat("x", artifactLimit+1)},
	} {
		if _, err := h.WriteArtifact("demo", model.Coordinator, bad.name, bad.text); err == nil {
			t.Errorf("WriteArtifact(%q, %d bytes) should fail", bad.name, len(bad.text))
		}
	}
	if _, _, err := h.ReadArtifact("demo", "nope"); err == nil {
		t.Error("a missing artifact should be an error")
	}
	as, _ := h.Artifacts("demo")
	if len(as) != 1 || as[0].Name != "plan" {
		t.Fatalf("artifacts = %+v", as)
	}
	evs, _ := h.Events("demo", model.Coordinator, 10)
	if e := evs[len(evs)-1]; e.Kind != model.EventArtifact || e.Detail != "plan" || e.Version != 2 {
		t.Errorf("last event = %+v", e)
	}
	seen := false
	for len(ch) > 0 {
		if u := <-ch; u.Kind == model.UpdateArtifact && u.Artifact.Version == 2 {
			seen = true
		}
	}
	if !seen {
		t.Error("subscribers were not told")
	}
}

func TestPersonEditsReachTheWriterAsOneDiff(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	doc := "# Plan\n\n## Store\n\none\ntwo\nthree\n\n## Tunnel\n\nssh\n"
	if _, err := h.WriteArtifact("demo", model.Coordinator, "plan", doc); err != nil {
		t.Fatal(err)
	}
	a, _, err := h.EditArtifact("demo", "plan", strings.Replace(doc, "two", "TWO", 1), doc, 1, false)
	if err != nil || a.Version != 2 || !a.UserEdit {
		t.Fatalf("first edit = %+v, %v", a, err)
	}
	if _, _, err := h.EditArtifact("demo", "plan", strings.Replace(doc, "two", "deux", 1), doc, 1, false); err == nil {
		t.Error("an edit of the same line from an old version should be refused")
	}
	if a, _, err = h.EditArtifact("demo", "plan", doc+"more\n", doc, 1, false); err != nil || a.Version != 3 {
		t.Fatalf("second edit = %+v, %v", a, err)
	}
	if len(f.requests()) != 0 {
		t.Fatal("an edit should not start a turn")
	}
	evs, _ := h.Events("demo", model.Coordinator, 10)
	if e := evs[len(evs)-1]; e.Kind != model.EventArtifact || e.From != model.User || e.Version != 3 {
		t.Errorf("the writer's transcript should show the edit, got %+v", e)
	}

	_ = h.Send("demo", model.User, model.Coordinator, "go on")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	_ = h.Send("demo", model.User, model.Coordinator, "and now?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	reqs := f.requests()
	want := "The person edited the artifact plan (v1 → v3). The change, as a unified diff:\n\n```diff\n" +
		"@@ -5,3 +5,3 @@ ## Store\n one\n-two\n+TWO\n three\n" +
		"@@ -11,2 +11,3 @@ ## Tunnel\n ssh\n+more\n \n```\n\nKeep their changes when you write it again.\n\n---\n\ngo on"
	if len(reqs) != 2 || reqs[0].Prompt != want {
		t.Fatalf("first prompt = %q", reqs[0].Prompt)
	}
	if strings.Contains(reqs[1].Prompt, "edited") {
		t.Error("the edit went to Claude twice")
	}
}

func TestPersonStartsADocTheCoordinatorWorksFrom(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	doc := "# Launch\n\n- [ ] write the API\n- [ ] ship it\n"
	a, text, err := h.EditArtifact("demo", "launch", doc, "", 0, false)
	if err != nil || a.Version != 1 || a.Session != model.Coordinator || !a.UserEdit || text != doc {
		t.Fatalf("start = %+v, %q, %v", a, text, err)
	}
	if _, _, err := h.EditArtifact("demo", "other", doc, "", 3, false); err == nil {
		t.Error("an edit of a missing artifact from a version should be refused")
	}
	if _, _, err := h.EditArtifact("demo", "Bad Name", doc, "", 0, false); err == nil {
		t.Error("a bad name should be refused")
	}
	if len(f.requests()) != 0 {
		t.Fatal("starting a doc should not start a turn")
	}
	_ = h.Send("demo", model.User, model.Coordinator, "go")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	reqs := f.requests()
	if len(reqs) != 1 || !strings.HasPrefix(reqs[0].Prompt, "The person started the artifact launch.") || !strings.Contains(reqs[0].Prompt, "- [ ] ship it") {
		t.Fatalf("prompt = %q", reqs[0].Prompt)
	}
}

func TestWriteOverAnUnseenEditIsRefused(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	_, _ = h.WriteArtifact("demo", model.Coordinator, "plan", "# Plan\n\nold\n")
	_, _, _ = h.EditArtifact("demo", "plan", "# Plan\n\nmine\n", "# Plan\n\nold\n", 1, false)
	_, err := h.WriteArtifact("demo", model.Coordinator, "plan", "# Plan\n\nnew\n")
	if err == nil || !strings.Contains(err.Error(), "+mine") || !strings.Contains(err.Error(), "Nothing was saved") {
		t.Fatalf("err = %v", err)
	}
	if _, text, _ := h.ReadArtifact("demo", "plan"); text != "# Plan\n\nmine\n" {
		t.Fatalf("the person's edit was lost: %q", text)
	}
	if a, err := h.WriteArtifact("demo", model.Coordinator, "plan", "# Plan\n\nmine and new\n"); err != nil || a.Version != 3 || a.UserEdit {
		t.Fatalf("a write after the refusal = %+v, %v", a, err)
	}
}

func TestLargeEditsAreToldAsCounts(t *testing.T) {
	old := "# Plan\n\n## Store\n\n" + strings.Repeat("a line\n", 10)
	now := "# Plan\n\n## Store\n\n" + strings.Repeat("a much longer line that changed\n", 400)
	note := editNote("plan", workspace.Edit{Version: 1, Text: old}, now, 2)
	if strings.Contains(note, "```") || !strings.Contains(note, "400 lines added, 10 removed") || !strings.Contains(note, "## Store") {
		t.Fatalf("note = %q", note)
	}
}

func TestWritersReadSeesTheEdit(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	_, _ = h.WriteArtifact("demo", model.Coordinator, "plan", "# Plan\n\nold\n")
	_, _, _ = h.EditArtifact("demo", "plan", "# Plan\n\nmine\n", "# Plan\n\nold\n", 1, false)
	if text, _ := h.ReadArtifactAs("demo", "nobody", "plan"); text != "# Plan\n\nmine\n" {
		t.Fatalf("another reader should get the text alone: %q", text)
	}
	text, err := h.ReadArtifactAs("demo", model.Coordinator, "plan")
	if err != nil || !strings.HasPrefix(text, "The person edited the artifact plan (v1 → v2)") || !strings.HasSuffix(text, "---\n\n# Plan\n\nmine\n") {
		t.Fatalf("the writer's read = %q, %v", text, err)
	}
	if a, err := h.WriteArtifact("demo", model.Coordinator, "plan", "# Plan\n\nmine, and more\n"); err != nil || a.Version != 3 {
		t.Fatalf("a write after the read should go through: %+v, %v", a, err)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "go on")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if reqs := f.requests(); len(reqs) != 1 || reqs[0].Prompt != "go on" {
		t.Fatalf("the edit was already seen; prompt = %q", reqs[0].Prompt)
	}
}

func TestMerge3(t *testing.T) {
	base := "# P\n\n## A\none\n\n## B\ntwo\n"
	for _, c := range []struct {
		mine, theirs, want string
		ok                 bool
	}{
		{"# P\n\n## A\nONE\n\n## B\ntwo\n", "# P\n\n## A\none\n\n## B\nTWO\n", "# P\n\n## A\nONE\n\n## B\nTWO\n", true},
		{"# P\n\n## A\nONE\n\n## B\ntwo\n", "# P\n\n## Aye\none\n\n## B\ntwo\n", "# P\n\n## Aye\nONE\n\n## B\ntwo\n", true},
		{"# P\n\n## A\nONE\n\n## B\ntwo\n", "# P\n\n## A\nUno\n\n## B\ntwo\n", "", false},
		{"# P\n\n## A\nONE\n\n## B\ntwo\n", "# P\n\n## A\nONE\n\n## B\ntwo\n", "# P\n\n## A\nONE\n\n## B\ntwo\n", true},
		{base + "mine\n", base + "theirs\n", "", false},
		{"# P\n\n## A\none\nmine\n\n## B\ntwo\n", base + "\n## C\nthree\n", "# P\n\n## A\none\nmine\n\n## B\ntwo\n\n## C\nthree\n", true},
	} {
		got, ok := merge3(base, c.mine, c.theirs)
		if ok != c.ok || got != c.want {
			t.Errorf("merge3(%q, %q) = %q, %v; want %q, %v", c.mine, c.theirs, got, ok, c.want, c.ok)
		}
	}
}

func TestFailedToolCallIsRecordedOnItsID(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Bash", Detail: "git push", ID: "tu1"})
		req.OnEvent(agent.Event{Kind: agent.KindToolFailed, ID: "tu1", Text: "denied"})
		return agent.Result{Text: "done", Tools: 1}
	}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "push"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	evs, _ := h.Events("demo", model.Coordinator, 0)
	var tools []model.Event
	for _, e := range evs {
		if e.Kind == model.EventTool {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "edit"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	r, err := workspace.Tool("demo", model.Coordinator, "tu1")
	want := model.ToolResult{ID: "tu1", Output: out, File: "a.md", Hunks: []model.Hunk{{OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1, Lines: []string{"-a", "+b"}}}}
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("kept result = %+v, %v", r, err)
	}
	evs, _ := h.Events("demo", model.Coordinator, 0)
	var done []model.Event
	for _, e := range evs {
		if strings.Contains(e.Text, out) {
			t.Fatalf("the output is in the transcript: %+v", e.Kind)
		}
		if e.Kind == model.EventToolDone {
			done = append(done, e)
		}
	}
	if len(done) != 1 || done[0].ID != "tu1" || done[0].Added != 1 || done[0].Removed != 1 || done[0].Rows != 1 {
		t.Fatalf("tool done events = %+v, want one with +1 -1 and 1 row", done)
	}
	if got, err := h.Tool("demo", model.Coordinator, "tu1"); err != nil || got.Output != out {
		t.Fatalf("Tool = %d bytes, %v", len(got.Output), err)
	}
	if _, err := h.Tool("demo", model.Coordinator, "tu9"); err == nil || !strings.Contains(err.Error(), "no result") {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if err := h.Send("demo", model.User, model.Coordinator, "again"); err != nil {
		t.Fatal(err)
	}
	<-seen
	coordinator := func() model.SessionView {
		vs, _ := h.Sessions("demo")
		for _, v := range vs {
			if v.Name == model.Coordinator {
				return v
			}
		}
		return model.SessionView{}
	}
	if c := coordinator().Context; c != 5000 {
		t.Fatalf("context during the turn = %d, want 5000", c)
	}
	gate <- struct{}{}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if c := coordinator().Context; c != 6000 {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	for _, msg := range []string{"first", "second"} {
		if err := h.Send("demo", model.User, model.Coordinator, msg); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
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
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }, MCPPort: 4242,
		Agents: map[string]Defaults{"big": {Model: "opus"}, "small": {Model: "haiku"}}, Coordinator: "big", Sessions: "small"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	for _, msg := range []string{"one", "/model sonnet", "two", "/model default", "three"} {
		if err := h.Send("demo", model.User, model.Coordinator, msg); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	}
	var got []string
	for _, r := range f.requests() {
		got = append(got, r.Model)
	}
	if !slices.Equal(got, []string{"opus", "sonnet", "opus"}) {
		t.Fatalf("models = %q", got)
	}
	if err := h.OpenSession("demo", model.Coordinator, "lint", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "lint", model.StateIdle)
	if reqs := f.requests(); reqs[len(reqs)-1].Model != "haiku" {
		t.Fatalf("session model = %q, want the sessions' setting", reqs[len(reqs)-1].Model)
	}
}

// TestSessionsRunTheCoordinatorsAgentUnlessSet: an agent for the sessions is
// optional, in the config and in a workspace.
func TestSessionsRunTheCoordinatorsAgentUnlessSet(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	var names []string
	var mu sync.Mutex
	f := &fake{}
	h, err := New(Config{MCPPort: 4242, Coordinator: "big",
		Agents: map[string]Defaults{"big": {Model: "opus"}, "small": {Model: "haiku"}},
		Factory: func(name string, _ workspace.Workspace, _ workspace.Session) agent.Agent {
			mu.Lock()
			defer mu.Unlock()
			names = append(names, name)
			return f
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return names[len(names)-1]
	}
	if err := h.OpenSession("demo", model.Coordinator, "lint", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "lint", model.StateIdle)
	if got := last(); got != "big" {
		t.Fatalf("session ran %q, want the coordinator's agent", got)
	}

	// The workspace's coordinator agent reaches its sessions too.
	if err := h.SetLocal("demo", "coordinator", "small"); err != nil {
		t.Fatal(err)
	}
	_ = h.Send("demo", model.User, "lint", "again")
	stateIs(t, h, "demo", "lint", model.StateIdle)
	if got := last(); got != "small" {
		t.Fatalf("session ran %q after :setlocal coordinator=small", got)
	}
	if err := h.SetLocal("demo", "sessions", "big"); err != nil {
		t.Fatal(err)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "hi")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if got := last(); got != "small" {
		t.Fatalf("coordinator ran %q, want small", got)
	}
	_ = h.Send("demo", model.User, "lint", "more")
	stateIs(t, h, "demo", "lint", model.StateIdle)
	if got := last(); got != "big" {
		t.Fatalf("session ran %q after :setlocal sessions=big", got)
	}
	if reqs := f.requests(); reqs[len(reqs)-1].Model != "opus" {
		t.Fatalf("model %q, want big's", reqs[len(reqs)-1].Model)
	}

	if err := h.SetLocal("demo", "sessions", "nope"); err == nil {
		t.Error("an agent not in the config should be refused")
	}
	if err := h.SetLocal("demo", "coordinator", ""); err != nil {
		t.Fatal(err)
	}
	if v := h.Workspaces()[0]; v.CoordinatorAgent != "big" || v.SessionsAgent != "big" || !slices.Equal(v.AgentNames, []string{"big", "small"}) {
		t.Fatalf("view = %+v", v)
	}
}

func TestContextWindowSettingCapsTheModelsWindow(t *testing.T) {
	for _, tc := range []struct{ model, setting, want int }{
		{1000000, 400000, 400000},
		{200000, 400000, 200000},
		{1000000, 0, 1000000},
	} {
		t.Setenv("NEOHARNESS_HOME", t.TempDir())
		f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
			return agent.Result{Text: "ok", Context: 1000, ContextWindow: tc.model}
		}}
		h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }, MCPPort: 4242,
			Agents: map[string]Defaults{"claude": {ContextWindow: tc.setting}}, Coordinator: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		pinned(t, h, "demo")
		_ = h.Send("demo", model.User, model.Coordinator, "hi")
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
		if got := view(t, h, "demo", model.Coordinator).ContextWindow; got != tc.want {
			t.Errorf("model %d, setting %d: window %d, want %d", tc.model, tc.setting, got, tc.want)
		}
		h.Close()
	}
}

func TestTheSummarySaysTheCoordinatorsState(t *testing.T) {
	gate := make(chan struct{})
	f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
		<-gate
		return agent.Result{Text: "ok"}
	}}
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "plan")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	for _, s := range h.Workspaces() {
		if s.Name == "demo" && (s.Coordinator != model.StateRunning || s.Counts[model.StateRunning] != 0) {
			t.Fatalf("summary = %+v; the coordinator runs, and it is not a session", s)
		}
	}
	close(gate)
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
}

func TestTheSummarySaysWhenTheWorkspaceWasLastUsed(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	before := time.Now().UTC()
	if err := h.PluginJournal(model.PluginTarget{Project: "demo", Session: model.Coordinator}, "picked a phase", false); err != nil {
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
		Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return &fake{} },
		Files: func(ctx context.Context, l model.Location, query string) ([]string, bool, error) {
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
	c, _ := h.Completions("demo", model.Coordinator, "")
	if !c.Many || len(c.Files) != 0 {
		t.Fatalf("with no query: %+v", c)
	}
	c, _ = h.Completions("demo", model.Coordinator, "mouse")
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
	h := newHub(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "long task")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	_ = h.Send("demo", model.User, model.Coordinator, "never mind")
	pending := view(t, h, "demo", model.Coordinator).Pending
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	if err := h.Unqueue("demo", model.Coordinator, pending[0].At); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", model.Coordinator); len(v.Pending) != 0 || v.Queued != 0 {
		t.Fatalf("after unqueue: pending %+v, queued %d", v.Pending, v.Queued)
	}

	if err := h.Stop("demo", model.Coordinator); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if n := len(f.requests()); n != 1 {
		t.Fatalf("%d turns; a stopped turn's message must not go again", n)
	}
	if err := h.Stop("demo", model.Coordinator); err == nil {
		t.Error("Stop with nothing running should say so")
	}
}

// A stop means stop: what you queued behind the turn waits for you.
// takeBackRun starts a turn on "long task" that runs until stopped; started
// says whether the agent gets to work on it first.
func takeBackRun(t *testing.T, started bool) (*Server, *fake) {
	t.Helper()
	f := &fake{}
	h := newHub(t, f)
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
	_ = h.Send("demo", model.User, model.Coordinator, "long task")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	if started {
		eventually(t, "the agent to start", func() bool {
			evs, _ := h.Events("demo", model.Coordinator, 50)
			return slices.ContainsFunc(evs, func(e model.Event) bool { return e.Kind == model.EventText })
		})
	}
	if err := h.TakeBack("demo", model.Coordinator); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	evs, _ := h.Events("demo", model.Coordinator, 50)
	if !slices.ContainsFunc(evs, func(e model.Event) bool { return e.Kind == model.EventTakeBack && e.Text == "long task" }) {
		t.Fatalf("the transcript must say the message was taken back: %+v", evs)
	}
	return h, f
}

func TestTakeBackBeforeTheAgentStartedTellsItNothing(t *testing.T) {
	h, f := takeBackRun(t, false)
	_ = h.Send("demo", model.User, model.Coordinator, "short task")
	eventually(t, "the next turn", func() bool { return len(f.requests()) == 2 })
	if p := f.requests()[1].Prompt; strings.Contains(p, "long task") {
		t.Fatalf("the agent never saw it, so nothing to take back: %q", p)
	}
}

func TestTakeBackAfterTheAgentStartedTellsItWithTheNextMessage(t *testing.T) {
	h, f := takeBackRun(t, true)
	_ = h.Send("demo", model.User, model.Coordinator, "short task")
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
	h := newHub(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "long task")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	_ = h.Send("demo", model.User, model.Coordinator, "next one")
	if err := h.Stop("demo", model.Coordinator); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if v := view(t, h, "demo", model.Coordinator); v.Waiting != "paused" || len(v.Pending) != 1 {
		t.Fatalf("after stop: waiting %q, pending %+v", v.Waiting, v.Pending)
	}
	if n := len(f.requests()); n != 1 {
		t.Fatalf("%d turns; the queued message must wait", n)
	}

	// A wake-up does not start it again; <CR> on the queued one does.
	hubMessage(h, wakeFrom, "fyi")
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if err := h.SendNow("demo", model.Coordinator, ""); err != nil {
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
	h := newHub(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "long task")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	_ = h.Send("demo", model.User, model.Coordinator, "next one")
	_ = h.Stop("demo", model.Coordinator)
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if err := h.Unqueue("demo", model.Coordinator, view(t, h, "demo", model.Coordinator).Pending[0].At); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
}

func TestWakeMeStartsATurn(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.WakeMe("demo", model.Coordinator, time.Hour, "first"); err != nil {
		t.Fatal(err)
	}
	if err := h.WakeMe("demo", model.Coordinator, 0, ""); err != nil {
		t.Fatal(err)
	}
	if v := view(t, h, "demo", model.Coordinator); !v.WakeAt.IsZero() {
		t.Fatalf("0 should cancel the wake-up; WakeAt %v", v.WakeAt)
	}
	if err := h.WakeMe("demo", model.Coordinator, 2*MaxWake, ""); err == nil {
		t.Error("a wake-up past MaxWake should fail")
	}

	_ = h.WakeMe("demo", model.Coordinator, time.Hour, "old note")
	_ = h.WakeMe("demo", model.Coordinator, 50*time.Millisecond, "check the benchmark")
	if v := view(t, h, "demo", model.Coordinator); v.WakeAt.IsZero() {
		t.Fatal("the view should say when the session wakes")
	}
	eventually(t, "the wake-up turn", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	p := f.requests()[0].Prompt
	if !strings.Contains(p, "Message from neoharness:\nYou asked to be woken now: check the benchmark") || strings.Contains(p, "old note") {
		t.Fatalf("wake-up prompt = %q", p)
	}
	if v := view(t, h, "demo", model.Coordinator); !v.WakeAt.IsZero() {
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
	cfg := Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	_ = h.WakeMe("demo", model.Coordinator, 100*time.Millisecond, "after the restart")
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.WakeMe("demo", model.Coordinator, time.Hour, "after the sleep")
	h.mu.Lock()
	wallClock = func() time.Time { return time.Now().Add(time.Hour) }
	h.mu.Unlock()
	eventually(t, "the wake-up after the sleep", func() bool {
		rs := f.requests()
		return len(rs) == 1 && strings.Contains(rs[0].Prompt, "after the sleep")
	})
	if v := view(t, h, "demo", model.Coordinator); !v.WakeAt.IsZero() {
		t.Error("a wake-up that came should be gone")
	}
}

// TestARestartedSessionGetsTheCurrentPrompt: a session lives for long, so
// after a restart it continues its conversation with the prompt as it is
// now, here changed by the todo plugin.
func TestARestartedSessionGetsTheCurrentPrompt(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{}
	cfg := Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	h.SetPluginPrompts(map[model.Role][]string{model.RoleSession: {"Keep a task list."}})
	_ = h.OpenSession("demo", model.User, "api", "hello")
	eventually(t, "the first turn", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", "api", model.StateIdle)
	h.Close()

	h2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h2.Close)
	_ = h2.Send("demo", model.User, "api", "again")
	eventually(t, "the turn after the restart", func() bool { return len(f.requests()) == 2 })
	first, second := f.requests()[0], f.requests()[1]
	if !second.Resume || second.Conversation != first.Conversation {
		t.Fatalf("the restarted session must continue its conversation: %+v / %+v", first, second)
	}
	if second.SystemPrompt == first.SystemPrompt || strings.Contains(second.SystemPrompt, "task list") {
		t.Errorf("the restarted session got the old prompt: %q", second.SystemPrompt)
	}
}

// TestYourMessageReopensAResolvedSession: writing to a resolved session means
// you want it back; the coordinator's message brings it back too, a
// session's does not.
func TestYourMessageReopensAResolvedSession(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "docs", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if err := h.Resolve("demo", model.Coordinator, "docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", model.User, "docs", "one more thing"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if reqs := f.requests(); !strings.Contains(reqs[len(reqs)-1].Prompt, "one more thing") {
		t.Fatalf("last prompt = %q, want your message to run", reqs[len(reqs)-1].Prompt)
	}

	if err := h.Resolve("demo", model.Coordinator, "docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", model.Coordinator, "docs", "and the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if reqs := f.requests(); !strings.Contains(reqs[len(reqs)-1].Prompt, "and the tests") {
		t.Fatalf("last prompt = %q, want the coordinator's message to run", reqs[len(reqs)-1].Prompt)
	}
	if evs, _ := h.Events("demo", "docs", 0); !slices.ContainsFunc(evs, func(e model.Event) bool { return e.Text == "Reopened by coordinator" }) {
		t.Fatal("the session should say the coordinator reopened it")
	}
}

// fullSession opens docs in demo, fills its context to 90% and resolves it.
// The fake answers a summary request with a summary.
func fullSession(t *testing.T, mode string) (*Server, *fake) {
	t.Helper()
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "Reply with only the summary") {
			return agent.Result{Text: "SUMMARY", Context: 100, ContextWindow: 1000}
		}
		return agent.Result{Text: "ok", Context: 900, ContextWindow: 1000}
	}
	h := newHub(t, f)
	h.cfg.CompactWarn, h.cfg.ReopenCompact = 80, mode
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "docs", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if err := h.Resolve("demo", model.Coordinator, "docs"); err != nil {
		t.Fatal(err)
	}
	return h, f
}

func TestReopenedFullSessionCompactsFirst(t *testing.T) {
	h, f := fullSession(t, ReopenCompact)
	if err := h.Send("demo", model.Coordinator, "docs", "more work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	r := f.requests()
	if len(r) != 3 || !strings.Contains(r[1].Prompt, "Reply with only the summary") {
		t.Fatalf("want the summary turn before the message: %+v", r)
	}
	if !strings.Contains(r[2].Prompt, "SUMMARY") || !strings.HasSuffix(r[2].Prompt, "more work") {
		t.Fatalf("the message should start the compacted session: %q", r[2].Prompt)
	}
}

func TestReopenedFullSessionAsksFirst(t *testing.T) {
	h, f := fullSession(t, "")
	if err := h.Send("demo", model.Coordinator, "docs", "more work"); err != nil {
		t.Fatal(err)
	}
	v := view(t, h, "demo", "docs")
	if v.State != model.StateWaiting || v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("want the message held: %+v", v)
	}
	evs, _ := h.Events("demo", "docs", 20)
	if !slices.ContainsFunc(evs, func(e model.Event) bool { return e.Kind == model.EventNote && strings.Contains(e.Text, "90% full") }) {
		t.Fatalf("the chat should say why it paused: %+v", evs)
	}
	if len(f.requests()) != 1 {
		t.Fatal("no turn should run before the person chooses")
	}
	// /compact: the summary first, then the held message.
	if err := h.Send("demo", model.User, "docs", "/compact"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	r := f.requests()
	if len(r) != 3 || !strings.Contains(r[1].Prompt, "Reply with only the summary") || !strings.HasSuffix(r[2].Prompt, "more work") {
		t.Fatalf("turns = %+v", r)
	}

	// Or send it as it is, and auto compact does not compact instead.
	h, f = fullSession(t, "")
	h.cfg.AutoCompact = 80
	_ = h.Send("demo", model.Coordinator, "docs", "more work")
	if err := h.SendNow("demo", "docs", ""); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if r := f.requests(); len(r) != 2 || !r[1].Resume || !strings.HasSuffix(r[1].Prompt, "more work") {
		t.Fatalf("turns = %+v", r)
	}
	if v := view(t, h, "demo", "docs"); v.Waiting != "" {
		t.Fatalf("the question should go: %+v", v)
	}
}

func TestReopenCompactOffAndSetlocal(t *testing.T) {
	h, f := fullSession(t, ReopenCompact)
	if err := h.SetLocal("demo", "reopen_compact", "never"); err == nil {
		t.Fatal("reopen_compact takes compact, ask or off")
	}
	if err := h.SetLocal("demo", "reopen_compact", ReopenOff); err != nil {
		t.Fatal(err)
	}
	ws := h.Workspaces()
	if ws[0].ReopenCompact != ReopenOff {
		t.Fatalf("workspace view = %+v", ws[0])
	}
	_ = h.Send("demo", model.Coordinator, "docs", "more work")
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if r := f.requests(); len(r) != 2 || !strings.HasSuffix(r[1].Prompt, "more work") {
		t.Fatalf("off sends the message as it is: %+v", r)
	}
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	pinned(t, h, "other")
	for _, s := range []struct{ ws, prompt string }{{"demo", "big"}, {"demo", "small"}, {"demo", "fails"}, {"other", "small"}} {
		if err := h.Send(s.ws, model.User, model.Coordinator, s.prompt); err != nil {
			t.Fatal(err)
		}
		want := model.StateIdle
		if s.prompt == "fails" {
			want = model.StateFailed
		}
		stateIs(t, h, s.ws, model.Coordinator, want)
	}
	sp, err := h.Cost("demo")
	if err != nil {
		t.Fatal(err)
	}
	if sp.Total != 2.75 || sp.Today != 2.75 || len(sp.Days) != 14 || sp.Days[13].Turns != 3 {
		t.Fatalf("total %v today %v days %+v", sp.Total, sp.Today, sp.Days)
	}
	if len(sp.Sessions) != 1 || sp.Sessions[0].Name != model.Coordinator || sp.Sessions[0].Turns != 3 {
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

func TestReadArtifactStaysInItsWorkspace(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	pinned(t, h, "other")
	if _, err := h.WriteArtifact("other", model.Coordinator, "secret", "# Secret\n"); err != nil {
		t.Fatal(err)
	}
	name := "../../other/artifacts/secret"
	if text, err := h.ReadArtifactAs("demo", model.Coordinator, name); err == nil {
		t.Errorf("ReadArtifactAs(%q) read another workspace: %q", name, text)
	}
	if _, text, err := h.ReadArtifact("demo", name); err == nil {
		t.Errorf("ReadArtifact(%q) read another workspace: %q", name, text)
	}
}

// "Always" on a call with no scope, such as a chained command, allows it once
// but stores no rule: a rule would let `rm -rf ~` through after
// `rm -rf build && make`.
func TestAlwaysWithNoScopeStoresNoRule(t *testing.T) {
	results := make(chan bool, 2)
	f := &fake{}
	h := newHub(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		for _, q := range []agent.Permission{
			{Tool: "Bash", Detail: "rm -rf build && make"},
			{Tool: "Bash", Detail: "rm -rf ~"},
		} {
			ok, _ := h.Permission(ctx, "demo", model.Coordinator, q)
			results <- ok
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "rebuild")

	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if err := h.Answer("demo", model.Coordinator, "", model.Always, ""); err != nil {
		t.Fatal(err)
	}
	if !<-results {
		t.Fatal("the chained command was denied")
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if v := view(t, h, "demo", model.Coordinator); v.Permission == nil || v.Permission.Detail != "rm -rf ~" {
		t.Fatalf("permission = %+v, want a card for rm -rf ~", v.Permission)
	}
	if err := h.Answer("demo", model.Coordinator, "", model.Deny, ""); err != nil {
		t.Fatal(err)
	}
	<-results
}

// TestAFailedTurnShowsOnTheBoardUntilTheSessionRunsAgain: the coordinator
// cannot read transcripts, so the board says why a session's last turn failed
// for as long as the session needs someone.
func TestAFailedTurnShowsOnTheBoardUntilTheSessionRunsAgain(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "try") {
			return agent.Result{ExitCode: 1, Stderr: "panic\nfake: crashed on purpose"}
		}
		return agent.Result{Text: "ok"}
	}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "flaky", "try"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "flaky", model.StateFailed)
	for _, msg := range []string{"one", "two"} {
		_ = h.Send("demo", model.User, model.Coordinator, msg)
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	}
	var coord []string
	for _, r := range f.requests() {
		if strings.HasPrefix(r.Prompt, "Sessions:") {
			coord = append(coord, r.Prompt)
		}
	}
	failed := "- flaky: failed. Last turn failed: the agent failed: fake: crashed on purpose.\n"
	if len(coord) != 2 || !strings.Contains(coord[0], failed) || !strings.Contains(coord[1], failed) {
		t.Fatalf("coordinator turns = %q, want the failure on both", coord)
	}
	if v := view(t, h, "demo", "flaky"); v.Reply != "" {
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "cache", "add a cache"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "cache", model.StateIdle)
	if v := view(t, h, "demo", "cache"); v.Reply != "All tests pass. Details below." {
		t.Fatalf("reply = %q", v.Reply)
	}
}

func workspaceView(t *testing.T, h *Server, name string) model.WorkspaceView {
	t.Helper()
	for _, v := range h.Workspaces() {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no workspace %s", name)
	return model.WorkspaceView{}
}

// hubMessage queues a message from the server itself for the coordinator of
// "demo", as a wake-up does.
func hubMessage(h *Server, from, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws := h.workspaces["demo"]
	h.enqueue(ws, ws.sessions[model.Coordinator], from, text)
}

// TestSessionsDoNotMessageTheCoordinator: the coordinator's chat is the
// person's and the coordinator's; its board shows how sessions stand.
func TestSessionsDoNotMessageTheCoordinator(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	for _, n := range []string{"api", "docs"} {
		if err := h.OpenSession("demo", model.Coordinator, n, "work"); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", n, model.StateIdle)
	}
	if err := h.Send("demo", "api", model.Coordinator, "done"); err == nil || !strings.Contains(err.Error(), "board") {
		t.Fatalf("err = %v, want a refusal that points to the board", err)
	}
	if err := h.Send("demo", "api", "docs", "I change README.md"); err != nil {
		t.Fatalf("a session messages a session: %v", err)
	}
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "start"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	if err := h.Send("demo", model.User, model.Coordinator, "see [image 1]", pngImage); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", model.User, model.Coordinator, "and [image 1]", gifImage); err != nil {
		t.Fatal(err)
	}
	if p := view(t, h, "demo", model.Coordinator).Pending; len(p) != 2 || p[0].Text != "see [image 1]" {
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
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	for what, send := range map[string]func() error{
		"not an image": func() error { return h.Send("demo", model.User, model.Coordinator, "x", []byte("<svg/>")) },
		"too many": func() error {
			return h.Send("demo", model.User, model.Coordinator, "x", slices.Repeat([][]byte{pngImage}, model.MaxImages+1)...)
		},
		"with a command": func() error { return h.Send("demo", model.User, model.Coordinator, "/model big", pngImage) },
		"from an agent":  func() error { return h.Send("demo", model.Coordinator, "api", "x", pngImage) },
	} {
		if err := send(); err == nil {
			t.Errorf("%s: want an error", what)
		}
	}
	if err := h.Send("demo", model.User, model.Coordinator, "", pngImage); err != nil {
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
	h := newHub(t, f)
	h.cfg.AutoCompact = 90
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "docs", "work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if n := len(f.requests()); n != 1 {
		t.Fatalf("a session with nothing to do should not compact: %d turns", n)
	}
	if err := h.Send("demo", model.Coordinator, "docs", "more work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "docs", model.StateIdle)
	r := f.requests()
	if len(r) != 3 || !strings.Contains(r[1].Prompt, "Reply with only the summary") {
		t.Fatalf("want the summary turn before the message: %d turns", len(r))
	}
	if !strings.Contains(r[2].Prompt, "SUMMARY") || !strings.HasSuffix(r[2].Prompt, "more work") {
		t.Fatalf("the message should start the compacted session: %q", r[2].Prompt)
	}
	if evs, _ := h.Events("demo", "docs", 0); !slices.ContainsFunc(evs, func(e model.Event) bool {
		return e.Kind == model.EventNote && strings.Contains(e.Text, "95% full")
	}) {
		t.Fatal("a note should say the context was compacted")
	}

	// A summary that fails is tried once, not before every message.
	summary = ""
	for _, text := range []string{"again", "and again"} {
		if err := h.Send("demo", model.Coordinator, "docs", text); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", "docs", model.StateIdle)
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
	_ = h.Send("demo", model.User, "docs", "/compact")
	stateIs(t, h, "demo", "docs", model.StateIdle)
	_ = h.Send("demo", model.Coordinator, "docs", "one")
	stateIs(t, h, "demo", "docs", model.StateIdle)
	_ = h.Send("demo", model.Coordinator, "docs", "two")
	stateIs(t, h, "demo", "docs", model.StateIdle)
	if n := len(f.requests()); n != 9 {
		t.Fatalf("turns = %d, want no compact with auto_compact=0", n)
	}
}

func TestTextwidthComesFromTheConfigAndSetlocal(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return &fake{} }, TextWidth: 100})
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	e := testPlugins(t, h, `neoharness.use("recap")`)
	if err := toolRecap(e, model.Coordinator, model.RoleCoordinator, "  Cache added;\n tests pass.  "); err != nil {
		t.Fatal(err)
	}
	v := view(t, h, "demo", model.Coordinator)
	if got := string(v.Plugins["recap"]["text"]); got != `"Cache added; tests pass."` {
		t.Fatalf("recap = %s", got)
	}
	h2, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }, MCPPort: 4242})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if v := view(t, h2, "demo", model.Coordinator); string(v.Plugins["recap"]["text"]) != `"Cache added; tests pass."` {
		t.Fatalf("recap after restart = %v", v.Plugins)
	}
}

func testPlugins(t *testing.T, h *Server, config string) *script.Engine {
	t.Helper()
	e, err := script.New(h, t.Logf, "", script.Source{Name: "plugins.lua", Text: config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

func toolRecap(e *script.Engine, name string, role model.Role, text string) error {
	_, err := e.CallTool(context.Background(), model.PluginTarget{Project: "demo", Session: name},
		role, "recap", map[string]any{"text": text})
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	testPlugins(t, h, `neoharness.use("todo")`)
	type todo struct{ ID, Text, State string }
	todos := func() []todo {
		var items []todo
		_ = json.Unmarshal(view(t, h, "demo", model.Coordinator).Plugins["todo"]["list"], &items)
		return items
	}

	if err := h.Send("demo", model.User, model.Coordinator, "plan"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	want := []todo{{ID: "1", Text: "Write the parser", State: agent.TodoActive}, {ID: "2", Text: "Add tests", State: agent.TodoPending}}
	eventually(t, "first task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "go on"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	want = []todo{{ID: "1", Text: "Write the lexer", State: agent.TodoDone}, {ID: "3", Text: "Ship it", State: agent.TodoPending}}
	eventually(t, "second task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("an update to an item it never saw must not add it: todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "finish"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	want = []todo{{ID: "1", Text: "Write the lexer", State: agent.TodoDone}, {ID: "3", Text: "Ship it", State: agent.TodoDone}}
	eventually(t, "finished task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("a done list stays: todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "next"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	want = []todo{{ID: "8", Text: "Plan the release", State: agent.TodoPending}}
	eventually(t, "next task list", func() bool { return slices.Equal(todos(), want) })
	if got := todos(); !slices.Equal(got, want) {
		t.Fatalf("a new item after a done list starts a new list: todos = %+v, want %+v", got, want)
	}

	if err := h.Send("demo", model.User, model.Coordinator, "/clear"); err != nil {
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
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	if err := h.Send("demo", model.User, model.Coordinator, "plan"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if got := view(t, h, "demo", model.Coordinator).Plugins["todo"]; len(got) != 0 {
		t.Fatalf("todos = %+v, want none", got)
	}
}

// newsScript is a session that does what its message asks: talk, recap,
// finish a todo item, write an artifact, fail, or run tools without a recap.
func newsScript(h **Server, e **script.Engine) func(ctx context.Context, req agent.Request) agent.Result {
	return func(ctx context.Context, req agent.Request) agent.Result {
		name := ""
		if _, rest, ok := strings.Cut(req.Prompt, "as "); ok {
			name = strings.Fields(rest)[0]
		}
		switch {
		case strings.Contains(req.Prompt, "please recap"):
			_ = toolRecap(*e, name, model.RoleSession, "Cache added")
			return agent.Result{Text: "Done.", Tools: 2}
		case strings.Contains(req.Prompt, "please finish"):
			req.OnEvent(agent.Event{Kind: agent.KindTodo, ID: "1", Text: "Add the route", State: agent.TodoActive})
			req.OnEvent(agent.Event{Kind: agent.KindTodo, ID: "1", State: agent.TodoDone})
		case strings.Contains(req.Prompt, "please write"):
			_, _ = (*h).WriteArtifact("demo", name, "plan", "# Plan\n")
		case strings.Contains(req.Prompt, "please fail"):
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed"}
		case strings.Contains(req.Prompt, "please run"):
			return agent.Result{Text: "Moved the store.", Tools: 3}
		}
		return agent.Result{Text: "Sure."}
	}
}

// TestNewsShowsOnceAndARunWithoutARecapShowsItsReply: each piece of news is
// on one board; a turn that ran tools and wrote no recap brings the start
// of its reply, and one with a recap does not.
func TestNewsShowsOnceAndARunWithoutARecapShowsItsReply(t *testing.T) {
	f := &fake{}
	var h *Server
	var e *script.Engine
	f.script = newsScript(&h, &e)
	h = newHub(t, f)
	pinned(t, h, "demo")
	e = testPlugins(t, h, `neoharness.use("recap"); neoharness.use("todo")`)
	for _, c := range [][2]string{{"run", "please run as run"}, {"rec", "please recap as rec"}, {"todo", "please finish as todo"}, {"art", "please write as art"}} {
		if err := h.OpenSession("demo", model.Coordinator, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
		stateIs(t, h, "demo", c[0], model.StateIdle)
	}
	eventually(t, "todo journal and board lines", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		ws, th, err := h.lookup("demo", "todo")
		return err == nil && th.pluginBoard["todo"] == "Tasks: 1/1 done" && len(newsOf(ws, "todo").Plugins) == 1
	})
	board := func(msg string) string {
		_ = h.Send("demo", model.User, model.Coordinator, msg)
		stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
		rs := f.requests()
		return rs[len(rs)-1].Prompt
	}
	first := board("status?")
	for _, want := range []string{
		"- run: idle.\n  New: reply: Moved the store.",
		"- rec: idle. Recap: Cache added.\n  New: recap.\n",
		"- todo: idle. Tasks: 1/1 done.\n  New: done: Add the route.",
		"- art: idle.\n  New: wrote plan.",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("first board = %q, want %q", first, want)
		}
	}
	if second := board("and now?"); strings.Contains(second, "New:") {
		t.Fatalf("news came twice: %q", second)
	}
}

// TestNewsOutlivesARestart: news the coordinator has not seen is saved with
// the journal, and on its board after the server starts again.
func TestNewsOutlivesARestart(t *testing.T) {
	f := &fake{}
	var h *Server
	var e *script.Engine
	f.script = newsScript(&h, &e)
	h = newHub(t, f)
	pinned(t, h, "demo")
	e = testPlugins(t, h, `neoharness.use("recap")`)
	if err := h.OpenSession("demo", model.Coordinator, "rec", "please recap as rec"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "rec", model.StateIdle)
	h.Close()
	f2 := &fake{}
	h2, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f2 }})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	_ = h2.Send("demo", model.User, model.Coordinator, "status?")
	eventually(t, "the turn", func() bool { return len(f2.requests()) == 1 })
	if p := f2.requests()[0].Prompt; !strings.Contains(p, "New: recap.") {
		t.Fatalf("report after restart = %q", p)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", model.StateBackground)
	if v := view(t, h, "demo", "api"); v.Background != 1 {
		t.Fatalf("view %+v, want 1 in the background", v)
	}
	if s := h.Workspaces()[0]; s.Counts[model.StateBackground] != 1 {
		t.Errorf("workspace counts %v", s.Counts)
	}
	close(done)
	stateIs(t, h, "demo", "api", model.StateIdle)
	v := view(t, h, "demo", "api")
	if v.Background != 0 || v.Reply != "the tests passed" {
		t.Fatalf("view %+v, want a finished turn", v)
	}
	evs, _ := h.Events("demo", "api", 0)
	var got []string
	for _, e := range evs {
		if e.Kind == model.EventTurnEnd || e.Kind == model.EventText {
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

// TestAMessageDuringBackgroundWorkRunsAtOnce: the agent takes a message
// while its work runs, so the message does not wait for the work.
func TestAMessageDuringBackgroundWorkRunsAtOnce(t *testing.T) {
	f := bgFake(make(chan struct{}))
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", model.StateBackground)
	if err := h.Send("demo", model.User, "api", "how is it going?"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message to run", func() bool {
		reqs := f.requests()
		return len(reqs) >= 3 && strings.Contains(reqs[2].Prompt, "how is it going?")
	})
	stateIs(t, h, "demo", "api", model.StateBackground)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api", "run the tests"); err != nil {
		t.Fatal(err)
	}
	<-ended
	if s := view(t, h, "demo", "api").State; s != model.StateBackground {
		t.Errorf("state %s once the work ended, want background until the agent's turn starts", s)
	}
	close(turn)
	stateIs(t, h, "demo", "api", model.StateIdle)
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "api", "read the queue"); err != nil {
		t.Fatal(err)
	}
	<-progressed
	stateIs(t, h, "demo", "api", model.StateBackground)
	if v := view(t, h, "demo", "api"); len(v.Subagents) != 1 || v.Subagents[0] != "a1" {
		t.Fatalf("view lists subagents %v, want a1", v.Subagents)
	}
	close(done)
	stateIs(t, h, "demo", "api", model.StateIdle)
	if v := view(t, h, "demo", "api"); len(v.Subagents) != 0 || v.Reply != "all done" {
		t.Fatalf("view %+v, want no subagent and the session's reply", v)
	}
	evs, _ := h.Events("demo", "api", 0)
	var got []string
	for _, e := range evs {
		switch e.Kind {
		case model.EventText, model.EventTool:
			got = append(got, fmt.Sprintf("%s:%s%s:%s", e.Kind, e.Text, e.Detail, e.Parent))
		case model.EventSubagent:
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
	h := newHub(t, f)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindSubagent, ID: "a1", Subagent: &agent.Subagent{Name: "run the tests", State: agent.SubagentRunning}})
		req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Bash", ID: "c1", Parent: "a1", Detail: "go test ./..."})
		h.Permission(ctx, "demo", model.Coordinator, agent.Permission{Tool: "Bash", Detail: "go test ./...", Call: "c1"})
		h.Permission(ctx, "demo", model.Coordinator, agent.Permission{Tool: "Bash", Detail: "go vet ./...", Call: "own"})
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "test it")
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if v := view(t, h, "demo", model.Coordinator); v.Permission == nil || v.Permission.From != "run the tests" {
		t.Fatalf("permission = %+v, want it from the subagent", v.Permission)
	}
	_ = h.Answer("demo", model.Coordinator, "", model.Allow, "")
	eventually(t, "the session's own ask", func() bool {
		v := view(t, h, "demo", model.Coordinator)
		return v.Permission != nil && v.Permission.Detail == "go vet ./..."
	})
	if v := view(t, h, "demo", model.Coordinator); v.Permission.From != "" {
		t.Fatalf("the session's own ask names %q", v.Permission.From)
	}
	_ = h.Answer("demo", model.Coordinator, "", model.Allow, "")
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
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.Send("demo", model.User, model.Coordinator, "start")
	stateIs(t, h, "demo", model.Coordinator, model.StateBackground)
	_ = h.Send("demo", model.User, model.Coordinator, "how is it going?")
	eventually(t, "the message to run", func() bool { return len(f.requests()) >= 3 })
	stateIs(t, h, "demo", model.Coordinator, model.StateBackground)
	if v := view(t, h, "demo", model.Coordinator); len(v.Subagents) != 1 {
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
	h := newHub(t, f)
	t.Cleanup(func() { close(gate) })
	pinned(t, h, "demo")
	if v := view(t, h, "demo", model.Coordinator); v.Allows(model.CanStop) || v.Allows(model.CanTakeBack) {
		t.Fatalf("an idle session can %v", v.Can)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "long task")
	stateIs(t, h, "demo", model.Coordinator, model.StateRunning)
	if v := view(t, h, "demo", model.Coordinator); !v.Allows(model.CanStop) || !v.Allows(model.CanTakeBack) {
		t.Fatalf("a running turn can %v", v.Can)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "next one")
	if err := h.Stop("demo", model.Coordinator); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", model.Coordinator, model.StateWaiting)
	if v := view(t, h, "demo", model.Coordinator); v.Allows(model.CanStop) {
		t.Fatalf("a paused session can %v", v.Can)
	}
	if err := h.Stop("demo", model.Coordinator); err == nil {
		t.Fatal("a paused session stopped")
	}
}
