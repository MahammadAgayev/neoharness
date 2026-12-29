package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

// The test binary is also the fake `opencode acp`: with OC_FAKE set it
// answers ACP on stdin and stdout, and replays testdata/edit-turn.ndjson
// for a prompt. It logs each line it reads to OC_FAKE_LOG.
func TestMain(m *testing.M) {
	if mode := os.Getenv("OC_FAKE"); mode != "" {
		if strings.HasPrefix(mode, "progress-") {
			fakeProgress(mode)
			os.Exit(0)
		}
		if len(os.Args) > 1 && os.Args[1] == "api" {
			fakeStored()
			os.Exit(0)
		}
		fakeACP(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeProgress(mode string) {
	if mode == "progress-total" && len(os.Args) == 5 && os.Args[3] == "get" && os.Args[4] == "/api/session/ses_test" {
		fmt.Println(`{"data":{"cost":1.5}}`)
		return
	}
	if len(os.Args) != 7 || os.Args[1] != "api" || os.Args[2] != "--standalone" ||
		os.Args[3] != "post" || os.Args[4] != "/api/session/ses_test/generate" || os.Args[5] != "--data" {
		fmt.Fprintln(os.Stderr, "incorrect progress command")
		os.Exit(1)
	}
	var body map[string]string
	if json.Unmarshal([]byte(os.Args[6]), &body) != nil || body["prompt"] != "Give an answer." ||
		!strings.Contains(os.Getenv("OPENCODE_CONFIG_CONTENT"), `"neoharness"`) {
		os.Exit(1)
	}
	switch mode {
	case "progress-missing":
		fmt.Fprintln(os.Stderr, "HTTP 404")
		os.Exit(1)
	case "progress-cancel":
		time.Sleep(30 * time.Second)
	case "progress-invalid":
		fmt.Println(`{"data":{"text":"not an estimate","cost":0.25}}`)
	default:
		fmt.Println(`{"data":{"text":"{\"percent\":40,\"left\":\"write the test\"}","cost":0.25}}`)
	}
}

func fakeACP(mode string) {
	log, _ := os.OpenFile(os.Getenv("OC_FAKE_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 16*1024*1024)
	out := json.NewEncoder(os.Stdout)
	read := func() (map[string]any, bool) {
		if !in.Scan() {
			return nil, false
		}
		fmt.Fprintln(log, in.Text())
		var m map[string]any
		_ = json.Unmarshal(in.Bytes(), &m)
		return m, true
	}
	model, effort := "anthropic/a", "default"
	options := func() map[string]any {
		return map[string]any{"configOptions": []any{
			map[string]any{"id": "model", "currentValue": model, "options": []any{
				map[string]any{"value": "anthropic/a", "name": "anthropic/A"}, map[string]any{"value": "openai/b", "name": "openai/B"}}},
			map[string]any{"id": "effort", "currentValue": effort, "options": []any{
				map[string]any{"value": "low"}, map[string]any{"value": "high"}, map[string]any{"value": "default"}}},
		}}
	}
	reply := func(id any, result any) { _ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	for {
		m, ok := read()
		if !ok {
			return
		}
		id, params := m["id"], m["params"].(map[string]any)
		switch m["method"] {
		case "initialize":
			reply(id, map[string]any{"protocolVersion": 1})
		case "session/new":
			r := options()
			r["sessionId"] = "ses_test"
			reply(id, r)
		case "session/resume":
			if params["sessionId"] == "ses_gone" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32602, "message": "Invalid params: session not found: ses_gone"}})
				continue
			}
			if mode == "compact" {
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_test","update":{"sessionUpdate":"session_info_update","_meta":{"opencode/compaction":{"messageId":"msg_old","reason":"auto","status":"completed"}}}}}`)
			}
			reply(id, options())
		case "session/set_config_option":
			switch params["configId"] {
			case "model":
				model = params["value"].(string)
			case "effort":
				effort = params["value"].(string)
			}
			reply(id, options())
		case "session/prompt":
			switch mode {
			case "hang":
				for {
					c, ok := read()
					if !ok {
						return
					}
					if c["method"] == "session/cancel" {
						reply(id, map[string]any{"stopReason": "cancelled"})
						break
					}
				}
			case "exit":
				os.Exit(3)
			case "background", "background-race", "background-silent", "background-long":
				fakeBackground(mode, id, out)
			case "trail":
				replay(id, out, read)
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "LATE"}}}})
			default:
				replay(id, out, read)
			}
		}
	}
}

// replay sends the recorded turn, and waits for the answer to each
// permission question before it goes on.
func replay(id any, out *json.Encoder, read func() (map[string]any, bool)) {
	f, _ := os.Open(os.Getenv("OC_FAKE_FIXTURE"))
	defer f.Close()
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 16*1024*1024)
	for lines.Scan() {
		var m map[string]any
		_ = json.Unmarshal([]byte(strings.ReplaceAll(lines.Text(), "/work", os.Getenv("OC_FAKE_WORK"))), &m)
		if _, ok := m["result"]; ok {
			m["id"] = id
			_ = out.Encode(m)
			return
		}
		_ = out.Encode(m)
		if m["method"] == "session/request_permission" {
			for {
				r, ok := read()
				if !ok || fmt.Sprint(r["id"]) == fmt.Sprint(m["id"]) && r["method"] == nil {
					break
				}
			}
		}
	}
}

// fake makes an agent that runs the fake in mode, and returns the file the
// fake logs to. The recorded turn's folder /work becomes work, the folder
// the test's turns run in.
func fake(t *testing.T, mode string) (*Agent, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("OC_FAKE", mode)
	t.Setenv("OC_FAKE_LOG", log)
	t.Setenv("OC_FAKE_WORK", work(t))
	fixture, err := filepath.Abs(filepath.Join("testdata", "edit-turn.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OC_FAKE_FIXTURE", fixture)
	p := NewProvider()
	t.Cleanup(p.Close)
	return p.Agent(agent.Settings{Command: []string{os.Args[0]}}).(*Agent), log
}

// work is the folder of the test's turns.
func work(t *testing.T) string {
	t.Helper()
	if w := os.Getenv("OC_FAKE_WORK"); w != "" {
		return w
	}
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// sent returns the messages the fake read.
func sent(t *testing.T, log string) []map[string]any {
	t.Helper()
	b, _ := os.ReadFile(log)
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func count(msgs []map[string]any, method string) int {
	n := 0
	for _, m := range msgs {
		if m["method"] == method {
			n++
		}
	}
	return n
}

// The recorded turn runs `git status`, reads notes.txt and edits it. The
// read-only command goes ahead without the person; the edit asks them, in
// the server's terms, and comes back as a change with its hunk.
func TestRecordedTurn(t *testing.T) {
	a, log := fake(t, "replay")
	var asked []agent.Permission
	var got []agent.Event
	var active context.Context
	res, err := a.Run(context.Background(), agent.Request{
		Prompt: "go", Cwd: work(t), Conversation: "a-uuid",
		SystemPrompt: "You are the session x.",
		Harness:      agent.Harness{URL: "http://127.0.0.1:4242/mcp", Token: "tok"},
		Permit: func(ctx context.Context, q agent.Permission) (bool, string) {
			asked = append(asked, q)
			return true, ""
		},
		OnEvent: func(e agent.Event) {
			if e.Kind == agent.KindPromptStarted {
				p := e.Prompt
				if active != nil || p == nil || p.Context.Err() != nil || p.Conversation != "ses_test" || p.Model != "anthropic/a" {
					t.Fatalf("prompt started with %+v", p)
				}
				active = p.Context
			}
			got = append(got, e)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.Err() != context.Canceled {
		t.Fatal("the adapter did not close the prompt")
	}
	w := work(t)
	if want := []agent.Permission{{Tool: "edit", Detail: w + "/notes.txt", Scope: w + "/"}}; !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v, want %+v", asked, want)
	}
	var starts []string
	var edit agent.Event
	for _, e := range got {
		switch e.Kind {
		case agent.KindToolStart:
			starts = append(starts, e.Tool+" "+e.Detail)
		case agent.KindToolDone:
			if e.File != "" {
				edit = e
			}
		}
	}
	if want := []string{"shell git status", "read notes.txt", "edit notes.txt"}; !reflect.DeepEqual(starts, want) {
		t.Errorf("tool starts %q, want %q", starts, want)
	}
	if want := []agent.Hunk{{OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2, Lines: []string{" hello", "-world", "+there"}}}; edit.File != w+"/notes.txt" || !reflect.DeepEqual(edit.Hunks, want) {
		t.Errorf("edit = %q %+v, want notes.txt %+v", edit.File, edit.Hunks, want)
	}
	if res.Text != "Done." || res.Tools != 3 || res.Conversation != "ses_test" || res.ExitCode != 0 {
		t.Errorf("result = %+v", res)
	}
	if res.Context != 48170 || res.ContextWindow != 1000000 || math.Abs(res.Cost-0.00646) > 0.0001 || res.Tokens != 144255 || res.Model != "anthropic/a" {
		t.Errorf("usage = context %d/%d, cost %v, tokens %d, model %q", res.Context, res.ContextWindow, res.Cost, res.Tokens, res.Model)
	}

	msgs := sent(t, log)
	var new, mode map[string]any
	var outcomes []string
	for _, m := range msgs {
		switch {
		case m["method"] == "session/new":
			new = m["params"].(map[string]any)
		case m["method"] == "session/set_config_option" && m["params"].(map[string]any)["configId"] == "mode":
			mode = m
		case m["method"] == nil:
			outcomes = append(outcomes, m["result"].(map[string]any)["outcome"].(map[string]any)["optionId"].(string))
		}
	}
	if mode == nil || mode["params"].(map[string]any)["value"] != "neoharness" {
		t.Errorf("no session/set_config_option mode=neoharness in %v", msgs)
	}
	if fmt.Sprint(new["mcpServers"]) != "[map[headers:[map[name:Authorization value:Bearer tok]] name:neoharness type:http url:http://127.0.0.1:4242/mcp]]" {
		t.Errorf("mcpServers = %v", new["mcpServers"])
	}
	if want := []string{"once", "once"}; !reflect.DeepEqual(outcomes, want) {
		t.Errorf("answers %q, want %q", outcomes, want)
	}
}

func TestOpenCodeReportsOnlyLiveCompletedCompaction(t *testing.T) {
	a, _ := fake(t, "compact")
	fixture := filepath.Join(t.TempDir(), "compact.ndjson")
	turn := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_test","update":{"sessionUpdate":"session_info_update","_meta":{"opencode/compaction":{"messageId":"msg_failed","reason":"auto","status":"failed"}}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_test","update":{"sessionUpdate":"session_info_update","_meta":{"opencode/compaction":{"messageId":"msg_new","reason":"auto","status":"started"}}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_test","update":{"sessionUpdate":"session_info_update","_meta":{"opencode/compaction":{"messageId":"msg_new","reason":"auto","status":"completed"}}}}}
{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}
`
	if err := os.WriteFile(fixture, []byte(turn), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OC_FAKE_FIXTURE", fixture)
	var completed []string
	_, err := a.Run(context.Background(), agent.Request{
		Prompt: "go", Cwd: work(t), Conversation: "ses_test", Resume: true,
		OnEvent: func(e agent.Event) {
			if e.Kind == agent.KindCompacted {
				completed = append(completed, e.ID)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"msg_new"}; !reflect.DeepEqual(completed, want) {
		t.Fatalf("completed compactions = %v, want %v", completed, want)
	}
}

// A deny rejects the call; opencode then ends the turn.
func TestDenyRejects(t *testing.T) {
	a, log := fake(t, "replay")
	_, err := a.Run(context.Background(), agent.Request{Prompt: "go", Cwd: work(t),
		Permit: func(context.Context, agent.Permission) (bool, string) { return false, "no" }})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	for _, m := range sent(t, log) {
		if m["method"] == nil {
			outcomes = append(outcomes, m["result"].(map[string]any)["outcome"].(map[string]any)["optionId"].(string))
		}
	}
	if want := []string{"once", "reject"}; !reflect.DeepEqual(outcomes, want) {
		t.Errorf("answers %q, want %q: git status needs no one, the edit is denied", outcomes, want)
	}
}

// The next turn of a conversation reuses its process, and changes the model
// and effort only when the request names others.
func TestNextTurnReusesTheProcess(t *testing.T) {
	a, log := fake(t, "replay")
	allow := func(context.Context, agent.Permission) (bool, string) { return true, "" }
	res, err := a.Run(context.Background(), agent.Request{Prompt: "one", Cwd: work(t), Permit: allow})
	if err != nil {
		t.Fatal(err)
	}
	res, err = a.Run(context.Background(), agent.Request{Prompt: "two", Cwd: work(t), Conversation: res.Conversation, Resume: true,
		Model: "openai/b", Effort: "high", Permit: allow})
	if err != nil {
		t.Fatal(err)
	}
	msgs := sent(t, log)
	if n := count(msgs, "initialize"); n != 1 {
		t.Errorf("%d processes, want 1", n)
	}
	if n := count(msgs, "session/set_config_option"); n != 3 {
		t.Errorf("%d config changes, want mode, model and effort", n)
	}
	// With no /effort any more, the process goes back to the model's own.
	if _, err := a.Run(context.Background(), agent.Request{Prompt: "three", Cwd: work(t), Conversation: "ses_test", Resume: true,
		Model: "openai/b", Permit: allow}); err != nil {
		t.Fatal(err)
	}
	last := sent(t, log)
	var efforts []any
	for _, m := range last {
		if m["method"] == "session/set_config_option" && m["params"].(map[string]any)["configId"] == "effort" {
			efforts = append(efforts, m["params"].(map[string]any)["value"])
		}
	}
	if fmt.Sprint(efforts) != "[high default]" {
		t.Errorf("efforts set %v, want [high default]", efforts)
	}
	if res.Model != "openai/b" || res.Conversation != "" {
		t.Errorf("result = model %q, conversation %q; want openai/b and none, as the id did not change", res.Model, res.Conversation)
	}
	if got := a.Efforts(); !reflect.DeepEqual(got, []string{"low", "high"}) {
		t.Errorf("efforts = %q", got)
	}
	if got := a.Models(context.Background()); len(got) != 2 || got[1].Name != "openai/b" || got[1].Label != "openai/B" {
		t.Errorf("models = %+v", got)
	}
}

// What opencode writes after a turn ended is not the next turn's.
func TestLinesBetweenTurnsAreDropped(t *testing.T) {
	a, _ := fake(t, "trail")
	allow := func(context.Context, agent.Permission) (bool, string) { return true, "" }
	res, err := a.Run(context.Background(), agent.Request{Prompt: "one", Cwd: work(t), Permit: allow})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	var got []agent.Event
	if _, err := a.Run(context.Background(), agent.Request{Prompt: "two", Cwd: work(t), Conversation: res.Conversation, Resume: true, Permit: allow,
		OnEvent: func(e agent.Event) { got = append(got, e) }}); err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		if strings.Contains(e.Text, "LATE") {
			t.Fatalf("the next turn got %+v", e)
		}
	}
}

// A process that died between turns is replaced, and the conversation
// resumes in the new one.
func TestDeadProcessIsReplaced(t *testing.T) {
	a, log := fake(t, "replay")
	allow := func(context.Context, agent.Permission) (bool, string) { return true, "" }
	res, err := a.Run(context.Background(), agent.Request{Prompt: "one", Cwd: work(t), Permit: allow})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := a.p.pool.Take(res.Conversation, "")
	a.p.pool.Put(res.Conversation, c, idleFor)
	c.Kill()
	time.Sleep(100 * time.Millisecond)
	res, err = a.Run(context.Background(), agent.Request{Prompt: "two", Cwd: work(t), Conversation: res.Conversation, Resume: true, Permit: allow})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("result %+v, err %v", res, err)
	}
	msgs := sent(t, log)
	if n, r := count(msgs, "initialize"), count(msgs, "session/resume"); n != 2 || r != 1 {
		t.Errorf("%d processes and %d resumes, want 2 and 1", n, r)
	}
}

// A new process resumes the conversation by its id.
func TestResumeInANewProcess(t *testing.T) {
	a, log := fake(t, "replay")
	res, err := a.Run(context.Background(), agent.Request{Prompt: "go", Cwd: work(t), Conversation: "ses_old", Resume: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Lost {
		t.Fatalf("result = %+v", res)
	}
	if n := count(sent(t, log), "session/resume"); n != 1 {
		t.Errorf("%d resumes, want 1", n)
	}
	// opencode counted the session's cost before this process; with no
	// earlier total to subtract, the turn reports none rather than all of it.
	if res.Cost != 0 {
		t.Errorf("cost = %v, want 0", res.Cost)
	}
}

// opencode's "session not found", and an id it never made, are a lost
// conversation: the caller starts a new one.
func TestLostConversation(t *testing.T) {
	a, log := fake(t, "replay")
	for _, id := range []string{"ses_gone", "6f1c0e8e-claude-uuid"} {
		res, err := a.Run(context.Background(), agent.Request{Prompt: "go", Cwd: work(t), Conversation: id, Resume: true})
		if err != nil || !res.Lost {
			t.Errorf("%s: result %+v, err %v; want Lost", id, res, err)
		}
	}
	if n := count(sent(t, log), "initialize"); n != 1 {
		t.Errorf("%d processes, want 1: a foreign id needs none", n)
	}
}

// A stop cancels the turn and keeps the process for the next one.
func TestStopCancelsTheTurn(t *testing.T) {
	a, log := fake(t, "hang")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan agent.Result)
	go func() {
		res, _ := a.Run(ctx, agent.Request{Prompt: "go", Cwd: work(t)})
		done <- res
	}()
	deadline := time.Now().Add(5 * time.Second)
	for count(sent(t, log), "session/prompt") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case res := <-done:
		if res.ExitCode != 0 || res.Conversation != "ses_test" {
			t.Errorf("result = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not stop")
	}
	if n := count(sent(t, log), "session/cancel"); n != 1 {
		t.Errorf("%d cancels, want 1", n)
	}
	if _, ok := a.p.pool.Take("ses_test", ""); !ok {
		t.Error("the process was not kept")
	}
}

// A process that dies in a turn fails it.
func TestExitFailsTheTurn(t *testing.T) {
	a, _ := fake(t, "exit")
	res, err := a.Run(context.Background(), agent.Request{Prompt: "go", Cwd: work(t)})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 {
		t.Errorf("exit code = %d, want 3", res.ExitCode)
	}
}

// The session's prompt goes in as instructions, which opencode adds to its
// own. Shell commands and edits ask.
func TestConfig(t *testing.T) {
	p := NewProvider()
	t.Cleanup(p.Close)
	a := p.Agent(agent.Settings{}).(*Agent)
	if !reflect.DeepEqual(a.Command, []string{"opencode"}) {
		t.Errorf("command = %q", a.Command)
	}
	cfg, err := a.config(agent.Request{SystemPrompt: "You are x."})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Agent        map[string]struct{ Permission map[string]string } `json:"agent"`
		Instructions []string                                          `json:"instructions"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"*": "allow", "bash": "ask", "edit": "ask"}; !reflect.DeepEqual(c.Agent["neoharness"].Permission, want) {
		t.Errorf("permission = %v", c.Agent["neoharness"].Permission)
	}
	if len(c.Instructions) != 1 {
		t.Fatalf("instructions = %q", c.Instructions)
	}
	if b, _ := os.ReadFile(c.Instructions[0]); string(b) != "You are x." {
		t.Errorf("prompt file holds %q", b)
	}
	p.Close()
	if _, err := os.Stat(c.Instructions[0]); !os.IsNotExist(err) {
		t.Error("Close left the prompt file")
	}
}

func TestPermissionScopes(t *testing.T) {
	for _, c := range []struct {
		name, kind, input string
		where             []string
		want              agent.Permission
		readOnly          bool
	}{
		{"shell", "execute", `{"command":"git push origin main"}`, nil, agent.Permission{Tool: "shell", Detail: "git push origin main", Scope: "git push"}, false},
		{"shell", "execute", `{"command":"rm -rf build"}`, nil, agent.Permission{Tool: "shell", Detail: "rm -rf build"}, false},
		{"shell", "execute", `{"command":"git status"}`, nil, agent.Permission{Tool: "shell", Detail: "git status", Scope: "git status"}, true},
		// The card shows the command on one line; the check sees the newline.
		{"shell", "execute", `{"command":"ls\nrm important.txt"}`, nil, agent.Permission{Tool: "shell", Detail: "ls rm important.txt"}, false},
		{"edit", "edit", `{"path":"/src/app/x.go"}`, nil, agent.Permission{Tool: "edit", Detail: "/src/app/x.go", Scope: "/src/app/"}, false},
		{"write", "edit", `{"filePath":"/etc/hosts"}`, nil, agent.Permission{Tool: "write", Detail: "/etc/hosts"}, false},
		{"edit", "edit", `{"path":"x/y.go"}`, nil, agent.Permission{Tool: "edit", Detail: "/src/app/x/y.go", Scope: "/src/app/"}, false},
		{"edit", "edit", `{"path":"../other/y.go"}`, nil, agent.Permission{Tool: "edit", Detail: "/src/other/y.go"}, false},
		{"edit", "edit", `{"path":"y.go"}`, []string{"/src/app/y.go"}, agent.Permission{Tool: "edit", Detail: "/src/app/y.go", Scope: "/src/app/"}, false},
		// A change to several files is covered only when all are in the folder.
		{"apply_patch", "edit", `{}`, []string{"/src/app/a.go", "/home/me/.zshrc"}, agent.Permission{Tool: "apply_patch", Detail: "/src/app/a.go /home/me/.zshrc"}, false},
		{"webfetch", "fetch", `{"url":"https://go.dev/doc"}`, nil, agent.Permission{Tool: "webfetch", Detail: "https://go.dev/doc", Scope: "go.dev"}, false},
		{"glob", "search", `{"pattern":"*.go"}`, nil, agent.Permission{Tool: "glob", Detail: "*.go", Scope: "glob"}, false},
		// A tool of a kind not known to only read is scoped by its files,
		// never as a whole.
		{"apply_patch", "other", `{}`, []string{"/home/me/.zshrc"}, agent.Permission{Tool: "apply_patch", Detail: "/home/me/.zshrc"}, false},
		{"apply_patch", "other", `{}`, []string{"/src/app/a.go"}, agent.Permission{Tool: "apply_patch", Detail: "/src/app/a.go", Scope: "/src/app/"}, false},
		{"mystery", "", `{"x":"y"}`, nil, agent.Permission{Tool: "mystery"}, false},
	} {
		got, readOnly := ask(c.name, c.kind, json.RawMessage(c.input), c.where, "/src/app")
		if got != c.want || readOnly != c.readOnly {
			t.Errorf("ask(%s, %s, %q) = %+v, %v; want %+v, %v", c.name, c.input, c.where, got, readOnly, c.want, c.readOnly)
		}
	}
}

// An agent set to allow runs shell commands and edits without asking.
func TestConfigAllow(t *testing.T) {
	p := NewProvider()
	t.Cleanup(p.Close)
	cfg, err := p.Agent(agent.Settings{Permissions: "allow"}).(*Agent).config(agent.Request{})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Agent map[string]struct{ Permission map[string]string } `json:"agent"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"*": "allow"}; !reflect.DeepEqual(c.Agent["neoharness"].Permission, want) {
		t.Errorf("permission = %v, want %v", c.Agent["neoharness"].Permission, want)
	}
}
