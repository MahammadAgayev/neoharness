package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/agent/claude"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/script"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

type idle struct{}

func (idle) Name() string { return "idle" }
func (idle) Run(ctx context.Context, req agent.Request) (agent.Result, error) {
	return agent.Result{Text: "ok"}, nil
}

type withToken struct {
	token string
	next  http.RoundTripper
}

func (w withToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+w.token)
	return w.next.RoundTrip(r)
}

func setup(t *testing.T) (*server.Server, *httptest.Server) {
	t.Helper()
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := server.New(server.Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return idle{} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	dir := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.OpenFolder(dir); err != nil {
		t.Fatal(err)
	}
	if err := h.OpenCoordinator("demo"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(h, claude.Prompt{}))
	t.Cleanup(srv.Close)
	return h, srv
}

func token(t *testing.T, name string) string {
	t.Helper()
	ths, _ := workspace.Sessions("demo")
	for _, th := range ths {
		if th.Name == name {
			return th.Token
		}
	}
	t.Fatalf("no session %s", name)
	return ""
}

func connect(t *testing.T, srv *httptest.Server, tok string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   srv.URL,
		HTTPClient: &http.Client{Transport: withToken{tok, http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func call(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tool := range res.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func TestRecapToolComesFromTheSelectedLuaPlugin(t *testing.T) {
	h, _ := setup(t)
	makeClient := func(config, name string) *mcp.ClientSession {
		t.Helper()
		engine, err := script.New(h, t.Logf, "", script.Source{Name: "init.lua", Text: config})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(engine.Close)
		srv := httptest.NewServer(Handler(h, claude.Prompt{}, engine))
		t.Cleanup(srv.Close)
		return connect(t, srv, token(t, name))
	}
	if names := toolNames(t, makeClient(`neoharness.plugins.clear()`, model.Coordinator)); slices.Contains(names, "recap") {
		t.Fatalf("unregistered tool is visible: %v", names)
	}
	s := makeClient(`neoharness.use("recap")`, model.Coordinator)
	if message, failed := call(t, s, "recap", map[string]any{"text": "Everything passed."}); failed || message != "Recap kept." {
		t.Fatalf("recap tool returned %q, failed = %v", message, failed)
	}
	view, err := h.Whoami("demo", model.Coordinator)
	if err != nil || string(view.Plugins["recap"]["text"]) != `"Everything passed."` {
		t.Fatalf("recap state was not saved: %+v %v", view.Plugins, err)
	}
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}
	session := makeClient(`neoharness.use("recap")`, "api")
	if message, failed := call(t, session, "recap", map[string]any{"text": "Ready for review."}); failed || message != "Recap kept." {
		t.Fatalf("session recap returned %q, failed = %v", message, failed)
	}
}

func TestUnknownTokenIsRejected(t *testing.T) {
	_, srv := setup(t)
	req, _ := http.NewRequest("POST", srv.URL, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer nope")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// The person reads a decision a session needs in its reply; there is no
// question tool.
func TestNoSessionGetsAnAskTool(t *testing.T) {
	h, srv := setup(t)
	if err := h.OpenSession("demo", model.User, "api-tests", ""); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{model.Coordinator, "api-tests"} {
		if names := toolNames(t, connect(t, srv, token(t, who))); slices.Contains(names, "ask") {
			t.Fatalf("%s tools = %v", who, names)
		}
	}
}

func TestCoordinatorOpensSessionsAndSessionsCannot(t *testing.T) {
	h, srv := setup(t)
	coord := connect(t, srv, token(t, model.Coordinator))
	if names := toolNames(t, coord); !slices.Contains(names, "open_session") || !slices.Contains(names, "resolve_session") {
		t.Fatalf("coordinator tools = %v", names)
	}
	if out, isErr := call(t, coord, "open_session", map[string]any{"name": "api-tests", "brief": "write tests"}); isErr {
		t.Fatalf("open_session failed: %s", out)
	}
	if out, isErr := call(t, coord, "open_session", map[string]any{"name": "api-tests", "brief": "again"}); !isErr || !strings.Contains(out, "already exists") {
		t.Fatalf("duplicate name should be a tool error, got %q", out)
	}

	th := connect(t, srv, token(t, "api-tests"))
	names := toolNames(t, th)
	if slices.Contains(names, "open_session") || slices.Contains(names, "resolve_session") {
		t.Fatalf("a session must not get coordinator tools: %v", names)
	}
	out, _ := call(t, th, "whoami", nil)
	if !strings.Contains(out, "the session api-tests in workspace demo") {
		t.Errorf("whoami = %q", out)
	}
	out, _ = call(t, coord, "workspace_status", nil)
	if !strings.Contains(out, "api-tests") || !strings.Contains(out, "coordinator (you)") {
		t.Errorf("workspace_status = %q", out)
	}
	if out, isErr := call(t, th, "send_message", map[string]any{"to": "coordinator", "text": "done?"}); !isErr || !strings.Contains(out, "board") {
		t.Fatalf("a session messaged the coordinator: %q", out)
	}
	if out, isErr := call(t, coord, "send_message", map[string]any{"to": "api-tests", "text": "add a test"}); isErr {
		t.Fatalf("send_message: %s", out)
	}
	_ = h
}

func TestPermissionPromptRoundTrip(t *testing.T) {
	h, srv := setup(t)
	coord := connect(t, srv, token(t, model.Coordinator))

	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			vs, _ := h.Sessions("demo")
			if vs[0].Permission != nil {
				_ = h.Answer("demo", model.Coordinator, vs[0].Permission.ID, model.Allow, "")
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	out, _ := call(t, coord, "permission_prompt", map[string]any{
		"tool_name": "Bash",
		"input":     map[string]any{"command": "ls"},
	})
	var reply struct {
		Behavior     string         `json:"behavior"`
		UpdatedInput map[string]any `json:"updatedInput"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		t.Fatalf("reply %q: %v", out, err)
	}
	if reply.Behavior != "allow" || reply.UpdatedInput["command"] != "ls" {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestHarnessToolsNeverAsk(t *testing.T) {
	h, srv := setup(t)
	coord := connect(t, srv, token(t, model.Coordinator))
	out, _ := call(t, coord, "permission_prompt", map[string]any{
		"tool_name": "mcp__neoharness__whoami",
		"input":     map[string]any{},
	})
	if !strings.Contains(out, `"behavior":"allow"`) {
		t.Fatalf("the server's own tools must be allowed without asking: %s", out)
	}
	if vs, _ := h.Sessions("demo"); vs[0].Permission != nil {
		t.Fatal("no permission request should be left pending")
	}
}

// TestOnlySessionsReadSessions: the coordinator decides from the board, and
// asks a session when that is not enough, so it cannot retell a transcript.
func TestOnlySessionsReadSessions(t *testing.T) {
	h, srv := setup(t)
	if slices.Contains(toolNames(t, connect(t, srv, token(t, model.Coordinator))), "read_session") {
		t.Fatal("the coordinator has read_session")
	}
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(toolNames(t, connect(t, srv, token(t, "api"))), "read_session") {
		t.Fatal("a session has no read_session")
	}
}

// TestNoSessionReportsProgress: the reply says what a turn did, so no one
// writes progress lines.
func TestNoSessionReportsProgress(t *testing.T) {
	h, srv := setup(t)
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{model.Coordinator, "api"} {
		if slices.Contains(toolNames(t, connect(t, srv, token(t, n))), "report_progress") {
			t.Errorf("%s has report_progress", n)
		}
	}
}

func TestReadSessionNeedsATail(t *testing.T) {
	h, srv := setup(t)
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("demo", model.User, model.Coordinator, "plan the token fix"); err != nil {
		t.Fatal(err)
	}
	th := connect(t, srv, token(t, "api"))
	res, err := th.CallTool(context.Background(), &mcp.CallToolParams{Name: "read_session", Arguments: map[string]any{"name": model.Coordinator}})
	if err == nil && !res.IsError {
		t.Fatal("read_session without a tail should fail")
	}
	out, isErr := call(t, th, "read_session", map[string]any{"name": model.Coordinator, "tail": 10, "query": "token"})
	if isErr || !strings.Contains(out, "message from user: plan the token fix") {
		t.Fatalf("read_session = %q", out)
	}
}

func TestArtifactsBelongToTheWorkspace(t *testing.T) {
	h, srv := setup(t)
	coord := connect(t, srv, token(t, model.Coordinator))
	call(t, coord, "open_session", map[string]any{"name": "api-tests", "brief": "write tests"})
	th := connect(t, srv, token(t, "api-tests"))

	out, isErr := call(t, th, "write_artifact", map[string]any{"name": "test-plan", "content": "# Test plan\n\n- unit\n"})
	if isErr || !strings.Contains(out, "version 1") {
		t.Fatalf("write_artifact = %q", out)
	}
	if out, isErr := call(t, th, "write_artifact", map[string]any{"name": "Bad Name", "content": "# x"}); !isErr {
		t.Fatalf("a bad name should be a tool error, got %q", out)
	}
	out, _ = call(t, coord, "workspace_status", nil)
	if !strings.Contains(out, `test-plan: "Test plan" by api-tests, version 1`) {
		t.Errorf("workspace_status = %q", out)
	}
	if out, _ := call(t, coord, "read_artifact", map[string]any{"name": "test-plan"}); out != "# Test plan\n\n- unit\n" {
		t.Errorf("read_artifact = %q", out)
	}
	out, _ = call(t, coord, "write_artifact", map[string]any{"name": "test-plan", "content": "# Test plan\n\n- unit\n- e2e\n"})
	if !strings.Contains(out, "version 2") {
		t.Fatalf("an update by another session = %q", out)
	}
	a, _, err := h.ReadArtifact("demo", "test-plan")
	if err != nil || a.Session != model.Coordinator || a.Version != 2 {
		t.Fatalf("artifact = %+v, %v", a, err)
	}
}

func TestTranscriptTellsThePersonsEditApart(t *testing.T) {
	got := Transcript([]model.Event{
		{Kind: model.EventArtifact, Detail: "plan", Text: "Plan", Version: 1},
		{Kind: model.EventArtifact, From: model.User, Detail: "plan", Text: "Plan", Version: 2},
	})
	if !strings.Contains(got, `wrote artifact plan ("Plan"), version 1`) || !strings.Contains(got, "the person edited artifact plan, version 2") {
		t.Fatalf("transcript = %q", got)
	}
}

func TestTranscriptNamesTheFailedTool(t *testing.T) {
	got := Transcript([]model.Event{
		{Kind: model.EventTool, Tool: "Bash", Detail: "rm x", ID: "t1"},
		{Kind: model.EventTool, ID: "t1", Exit: 1, Text: "denied"},
		{Kind: model.EventTool, ID: "t2", Exit: 1},
	})
	if !strings.Contains(got, "the tool call failed: Bash: denied") || !strings.HasSuffix(strings.TrimSpace(got), "the tool call failed") {
		t.Fatalf("transcript = %q", got)
	}
}

func TestArtifactListShowsThePersonsEdit(t *testing.T) {
	got := Artifacts([]model.Artifact{{Name: "plan", Title: "Plan", Session: "api", Version: 3, UserEdit: true}})
	if !strings.Contains(got, `- plan: "Plan" by api, version 3, edited by the person`) {
		t.Fatalf("artifacts = %q", got)
	}
}

// TestTheCoordinatorPromptNamesItsTools: the prompt lists every tool the
// coordinator has, and no other.
// TestEachPromptNamesItsTools: the coordinator's and a session's prompts name
// exactly the tools each gets, so neither hears of a tool it lacks or lacks
// word of one it has.
func TestEachPromptNamesItsTools(t *testing.T) {
	h, srv := setup(t)
	if err := h.OpenSession("demo", model.User, "api", ""); err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile("`([a-z_]+)\\(")
	for name, prompt := range map[string]string{
		model.Coordinator: prompts.Coordinator(prompts.SessionInput{}),
		"api":             prompts.Session(prompts.SessionInput{Coordinator: true}),
	} {
		var want []string
		for _, n := range toolNames(t, connect(t, srv, token(t, name))) {
			if n != "permission_prompt" {
				want = append(want, n)
			}
		}
		slices.Sort(want)
		var got []string
		for _, m := range named.FindAllStringSubmatch(prompt, -1) {
			got = append(got, m[1])
		}
		slices.Sort(got)
		if got = slices.Compact(got); !slices.Equal(got, want) {
			t.Errorf("%s: the prompt names %v, the tools are %v", name, got, want)
		}
	}
}

// TestTranscriptKeepsASubagentsWorkApart: a subagent's text is not the
// session's reply; its start and its end are told once each.
func TestTranscriptKeepsASubagentsWorkApart(t *testing.T) {
	sub := func(state, summary string) model.Event {
		return model.Event{Kind: model.EventSubagent, ID: "a1", Subagent: &model.Subagent{Name: "read the queue", State: state, Summary: summary}}
	}
	got := Transcript([]model.Event{
		sub(model.SubagentRunning, ""),
		{Kind: model.EventText, Parent: "a1", Text: "the queue is a slice"},
		{Kind: model.EventTool, Parent: "a1", Tool: "Read", Detail: "queue.go"},
		sub(model.SubagentRunning, ""),
		sub(model.SubagentDone, "It drops one on a stop.\nMore."),
	})
	if strings.Contains(got, "the queue is a slice") || strings.Contains(got, "queue.go") {
		t.Fatalf("a subagent's work reads as the session's:\n%s", got)
	}
	if strings.Count(got, "subagent") != 2 || !strings.Contains(got, "subagent read the queue started") ||
		!strings.Contains(got, "subagent read the queue done: It drops one on a stop.") {
		t.Fatalf("transcript:\n%s", got)
	}
}
