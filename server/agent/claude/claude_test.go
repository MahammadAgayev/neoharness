package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/server/agent"
)

// feed replays a stream of NDJSON lines through the accumulator, the way the
// read loop does.
func feed(t *testing.T, lines []string) (*accumulator, []agent.Event) {
	t.Helper()
	var got []agent.Event
	acc := &accumulator{onEvent: func(e agent.Event) { got = append(got, e) }}
	for _, l := range lines {
		acc.consume([]byte(l))
	}
	return acc, got
}

// TestRealRunFixture parses a stream captured from an actual
// `claude -p --output-format stream-json` invocation. Recorded rather than
// invented so that a change to Claude's wire format fails here instead of
// quietly producing a display with nothing in it.
func TestRealRunFixture(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "real-run.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var got []agent.Event
	acc := &accumulator{onEvent: func(e agent.Event) { got = append(got, e) }}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		acc.consume(sc.Bytes())
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	// The captured run read one file and answered with its contents.
	if acc.tools != 1 {
		t.Errorf("tools = %d, want 1", acc.tools)
	}
	if acc.text != "pineapple" {
		t.Errorf("text = %q, want the result record's answer", acc.text)
	}
	if acc.isError {
		t.Error("isError = true, want false for a clean run")
	}
	// Cache reads dominate this capture, which is the point of summing the
	// components rather than reading input+output alone.
	if acc.tokens != 81422 {
		t.Errorf("tokens = %d, want 81422 (the highest total in the stream)", acc.tokens)
	}

	if !slices.Contains(acc.commands, "simplify") || !slices.Contains(acc.commands, "dev:pr-create") {
		t.Errorf("commands = %v, want the init record's slash commands", acc.commands)
	}
	if acc.model != "claude-opus-5[1m]" || acc.context != 40716 || acc.cost != 0.751725 || acc.models["claude-opus-5[1m]"].ContextWindow != 1000000 {
		t.Errorf("model %q context %d cost %v models %v", acc.model, acc.context, acc.cost, acc.models)
	}
	if slices.Contains(acc.commands, "doctor") {
		t.Error("commands include doctor, a terminal-only command")
	}

	var tools, texts, turns, results int
	for _, e := range got {
		switch e.Kind {
		case agent.KindToolStart:
			tools++
		case agent.KindToolDone:
			results++
		case agent.KindAssistantText:
			texts++
		case agent.KindTurnEnd:
			turns++
		}
	}
	if tools != 1 {
		t.Errorf("emitted %d tool events, want 1", tools)
	}
	if turns != 1 {
		t.Errorf("emitted %d turn events, want 1 — the result record ends the turn", turns)
	}
	if results != 1 {
		t.Errorf("emitted %d tool results, want 1", results)
	}
	// The six `system` records are machinery; surfacing them is the
	// firehose this design exists to avoid.
	if texts+tools+turns+results != len(got) {
		t.Errorf("emitted %d events, more than the %d accounted for", len(got), texts+tools+turns+results)
	}
}

// TestResultRecordWinsOverTheLastAssistantMessage: the CLI's own final answer
// is authoritative.
func TestResultRecordWinsOverTheLastAssistantMessage(t *testing.T) {
	acc, _ := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Let me check the tests."}]}}`,
		`{"type":"result","result":"Ran the suite, all green.\n\nPASS","is_error":false}`,
	})
	if !strings.Contains(acc.text, "PASS") {
		t.Fatalf("text = %q, want the result record", acc.text)
	}
}

// TestTrailingToolCallDoesNotBlankTheReply is the reason prose and tool_use
// are accumulated separately: a tool-call-only assistant message arriving
// after the reply must not empty it.
func TestTrailingToolCallDoesNotBlankTheReply(t *testing.T) {
	acc, _ := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Checked the diff.\n\nPASS"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/tmp/f"}}]}}`,
	})
	if !strings.Contains(acc.text, "PASS") {
		t.Fatalf("reply was lost, text = %q", acc.text)
	}
}

// TestEmptyResultDoesNotOverwrite guards the same property from the other
// side: a result record with nothing in it must leave real prose standing.
func TestEmptyResultDoesNotOverwrite(t *testing.T) {
	acc, _ := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"NEEDS_WORK"}]}}`,
		`{"type":"result","result":"   \n ","is_error":false}`,
	})
	if acc.text != "NEEDS_WORK" {
		t.Errorf("text = %q, want the real prose preserved", acc.text)
	}
}

// TestIsErrorIsRecorded: Claude reports a failed turn in the result record
// while still exiting zero.
func TestIsErrorIsRecorded(t *testing.T) {
	acc, _ := feed(t, []string{
		`{"type":"result","result":"hit the turn limit","is_error":true}`,
	})
	if !acc.isError {
		t.Error("isError = false, want true — a failed turn must not read as a reply")
	}
}

func TestToolDetailIsTheFirstStringArgument(t *testing.T) {
	_, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/tmp/p"}}]}}`,
	})
	if len(got) != 1 || got[0].Tool != "Read" || got[0].Detail != "/tmp/p" {
		t.Fatalf("got %+v", got)
	}
}

func TestToolDetailSkipsNonStringArguments(t *testing.T) {
	_, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"offset":10,"limit":5,"file_path":"/tmp/f.go"}}]}}`,
	})
	if got[0].Detail != "/tmp/f.go" {
		t.Errorf("Detail = %q, want the first string argument", got[0].Detail)
	}
}

func TestToolDetailCollapsesNewlines(t *testing.T) {
	// A bash heredoc must not turn one tool call into thirty display lines.
	_, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"cat <<EOF\nline one\nline two\nEOF"}}]}}`,
	})
	if got[0].Detail != "cat <<EOF line one line two EOF" {
		t.Errorf("Detail = %q, want one flattened line", got[0].Detail)
	}
}

func TestTokensAreMonotonic(t *testing.T) {
	// Usage is reported at unpredictable points and a later record may carry
	// less; a lower number must not walk the count back.
	acc, _ := feed(t, []string{
		`{"type":"assistant","message":{"content":[],"usage":{"input_tokens":400,"output_tokens":100}}}`,
		`{"type":"assistant","message":{"content":[],"usage":{"input_tokens":10,"output_tokens":5}}}`,
	})
	if acc.tokens != 500 {
		t.Errorf("tokens = %d, want 500", acc.tokens)
	}
}

func TestTokensIncludeCache(t *testing.T) {
	// Cache reads are real context the run paid to carry, and on a long run
	// they are most of it.
	acc, _ := feed(t, []string{
		`{"type":"result","result":"done","usage":{"input_tokens":1,"output_tokens":2,"cache_creation_input_tokens":30,"cache_read_input_tokens":400}}`,
	})
	if acc.tokens != 433 {
		t.Errorf("tokens = %d, want 433", acc.tokens)
	}
}

func TestTruncatedLineIsSkipped(t *testing.T) {
	// A process killed mid-write leaves a partial final line.
	acc, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"good"}]}}`,
		`{"type":"assistant","mess`,
	})
	if acc.text != "good" {
		t.Errorf("text = %q, want the complete line's prose", acc.text)
	}
	if len(got) != 1 {
		t.Errorf("emitted %d events, want 1 — a truncated line is not an event", len(got))
	}
}

func TestUserAndSystemRecordsAreIgnored(t *testing.T) {
	// Tool results come back as `user` records, and must never become the
	// reply.
	acc, got := feed(t, []string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"PASS"}]}}`,
	})
	if acc.text != "" {
		t.Errorf("text = %q, want empty — only assistant prose and the result count", acc.text)
	}
	if len(got) != 0 {
		t.Errorf("emitted %d events, want none", len(got))
	}
}

// --- command line ---

func TestArgsKeepThePromptOff(t *testing.T) {
	a := New()
	got := a.args(agent.Request{Prompt: "-do the thing"})

	if got[0] != "claude" {
		t.Errorf("args[0] = %q, want the default binary", got[0])
	}
	// The prompt goes on stdin, so a session can take the next one there.
	if slices.Contains(got, "-do the thing") {
		t.Errorf("args = %q, want the prompt on stdin", got)
	}
	joined := strings.Join(got, " ")
	for _, want := range []string{
		"-p --input-format stream-json",
		"--output-format stream-json",
		"--verbose",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q, got %q", want, joined)
		}
	}
}

func TestArgsUsesTheConfiguredCommand(t *testing.T) {
	// The deployment this exists for: claude reached through a wrapper.
	a := New("authwrap", "agent", "run", "claude")
	got := a.args(agent.Request{Prompt: "hi"})
	if strings.Join(got[:4], " ") != "authwrap agent run claude" {
		t.Errorf("args prefix = %q, want the configured command", got[:4])
	}
}

func TestArgsOmitsEmptyOptionals(t *testing.T) {
	got := strings.Join(New().args(agent.Request{Prompt: "hi"}), " ")
	for _, unwanted := range []string{"--append-system-prompt", "--session-id", "--resume", "--permission-prompt-tool", "--permission-mode"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("args should omit %s when unset, got %q", unwanted, got)
		}
	}
}

func TestArgsAppendsRatherThanReplacesTheSystemPrompt(t *testing.T) {
	// The role in the workspace is an overlay on a working coding agent, not a
	// replacement for one: --system-prompt here would discard Claude's own.
	got := strings.Join(New().args(agent.Request{Prompt: "hi", SystemPrompt: "be strict"}), " ")
	if !strings.Contains(got, "--append-system-prompt be strict") {
		t.Errorf("args = %q, want --append-system-prompt", got)
	}
	if strings.Contains(got, "--system-prompt be strict") {
		t.Error("the CLI's own system prompt must not be replaced")
	}
}

// --- sessions ---

// TestHubTurnsKeepPermissionChecks: a server session has a person watching, so
// it must never skip permission checks. Prompts go to the MCP tool instead.
func TestHubTurnsKeepPermissionChecks(t *testing.T) {
	got := strings.Join(New().args(agent.Request{
		Prompt:       "hi",
		Conversation: "11111111-1111-4111-8111-111111111111",
		Harness:      agent.Harness{URL: "http://127.0.0.1:4242/mcp", Token: "tok"},
	}), " ")
	if strings.Contains(got, "bypassPermissions") {
		t.Errorf("args = %q, want permission checks kept", got)
	}
	for _, want := range []string{
		"--session-id 11111111-1111-4111-8111-111111111111",
		"--permission-prompt-tool mcp__neoharness__permission_prompt",
		"--permission-mode auto",
		// No one can answer Claude's own question tool under -p; ask asks.
		"--disallowedTools AskUserQuestion",
		`--mcp-config {"mcpServers":{"neoharness":{"headers":{"Authorization":"Bearer tok"},"type":"http","url":"http://127.0.0.1:4242/mcp"}}}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("args missing %q, got %q", want, got)
		}
	}
}

// TestSessionAlreadyInUseIsResumed: a turn stopped after claude created the
// session, but before it said anything, leaves the caller thinking the session
// is new. Claude then refuses the id on every later turn; the adapter must
// continue the session instead.
func TestSessionAlreadyInUseIsResumed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	body := `#!/bin/sh
case "$*" in
*--resume*) echo '{"type":"result","result":"resumed","is_error":false}' ;;
*) echo "Error: Session ID abc is already in use." >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := New(script).Run(context.Background(), agent.Request{Prompt: "hi", Conversation: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Text != "resumed" {
		t.Fatalf("result = %+v, want the turn continued with --resume", res)
	}
}

// TestStopEndsTheTurnWhileOthersHoldTheOutput: a child in its own process
// group keeps the output open after claude is killed. A stopped turn must end at once all the same.
func TestStopEndsTheTurnWhileOthersHoldTheOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	// set -m puts sleep in its own process group, out of reach of the kill.
	body := "#!/bin/sh\nset -m\nsleep 30 &\necho '{\"type\":\"system\"}'\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _ = New(script).Run(ctx, agent.Request{Prompt: "hi"})
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("the stopped turn took %v to end", d)
	}
}

func TestUnknownConversationIsLost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	body := "#!/bin/sh\necho 'No conversation found with session ID: abc' >&2; exit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, resume := range []bool{true, false} {
		res, err := New(script).Run(context.Background(), agent.Request{Prompt: "hi", Conversation: "abc", Resume: resume})
		if err != nil || res.Lost != resume {
			t.Fatalf("resume %v: lost = %v, err = %v", resume, res.Lost, err)
		}
	}
}

func TestResumeContinuesTheConversation(t *testing.T) {
	got := strings.Join(New().args(agent.Request{Prompt: "hi", Conversation: "abc", Resume: true}), " ")
	if !strings.Contains(got, "--resume abc") || strings.Contains(got, "--session-id") {
		t.Errorf("args = %q, want --resume and no --session-id", got)
	}
}

// TestAResumedConversationTakesTheCurrentSystemPrompt: claude keeps a
// conversation's first system prompt on resume unless told not to, and a
// workspace lives longer than one version of its prompt.
func TestAResumedConversationTakesTheCurrentSystemPrompt(t *testing.T) {
	got := strings.Join(New().args(agent.Request{Prompt: "hi", Conversation: "abc", Resume: true, SystemPrompt: "be strict"}), " ")
	if !strings.Contains(got, "--system-prompt-snapshot off") {
		t.Errorf("args = %q, want --system-prompt-snapshot off", got)
	}
}

// TestAnOlderClaudeRunsWithoutTheSnapshotFlag: a remote host can have a
// claude from before --system-prompt-snapshot; it never kept the prompt.
func TestAnOlderClaudeRunsWithoutTheSnapshotFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	body := `#!/bin/sh
case "$*" in
*--system-prompt-snapshot*) echo "error: unknown option '--system-prompt-snapshot'" >&2; exit 1 ;;
*) echo '{"type":"result","result":"ok","is_error":false}' ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := New(script).Run(context.Background(), agent.Request{Prompt: "hi", Conversation: "abc", Resume: true, SystemPrompt: "be strict"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Text != "ok" {
		t.Fatalf("result = %+v, want the turn run without the flag", res)
	}
}

func TestTrimKeepsTheTail(t *testing.T) {
	// The error is at the end of a stderr dump, not the start.
	if got := trim("aaaabcde", 4); got != "bcde" {
		t.Errorf("trim = %q, want the last 4 chars", got)
	}
	if got := trim("  hi  ", 100); got != "hi" {
		t.Errorf("trim = %q, want trimmed", got)
	}
}

// TestBuiltinCommandOutputIsShown: /context and the like answer only in the
// result record.
func TestBuiltinCommandOutputIsShown(t *testing.T) {
	_, got := feed(t, []string{`{"type":"result","result":"## Context Usage\n31.7k / 400k","is_error":false}`})
	if len(got) != 2 || got[0].Kind != agent.KindAssistantText || !strings.Contains(got[0].Text, "Context Usage") {
		t.Fatalf("events = %+v", got)
	}
	_, got = feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"result","result":"Done.","is_error":false}`,
	})
	if len(got) != 2 {
		t.Fatalf("a normal reply must not show twice: %+v", got)
	}
}

func TestModelAndEffortFlags(t *testing.T) {
	args := strings.Join(New().args(agent.Request{Prompt: "hi", Model: "sonnet", Effort: "high"}), " ")
	if !strings.Contains(args, "--model sonnet") || !strings.Contains(args, "--effort high") {
		t.Fatalf("args = %s", args)
	}
}

func TestFailedToolResultIsReported(t *testing.T) {
	_, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"git push --force"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","is_error":true,"content":"Permission to use Bash was denied.\nmore"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu2","name":"Read","input":{"file_path":"a"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu2","content":[{"type":"text","text":"ok"}]}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu3","is_error":true,"content":[{"type":"text","text":"no such file"}]}]}}`,
	})
	got = slices.DeleteFunc(got, func(e agent.Event) bool { return e.Kind == agent.KindToolDone })
	if len(got) != 4 || got[0].ID != "tu1" {
		t.Fatalf("events = %+v", got)
	}
	if f := got[1]; f.Kind != agent.KindToolFailed || f.ID != "tu1" || f.Text != "Permission to use Bash was denied." {
		t.Fatalf("a denied call = %+v", f)
	}
	if f := got[3]; f.Kind != agent.KindToolFailed || f.Text != "no such file" {
		t.Fatalf("a failed call with text blocks = %+v", f)
	}
}

func TestPermissionPromptsInTheHubsTerms(t *testing.T) {
	for _, c := range []struct {
		tool, input string
		want        agent.Permission
	}{
		{"Bash", `{"command":"go  test ./..."}`, agent.Permission{Tool: "Bash", Detail: "go test ./...", Scope: "go test"}},
		{"Bash", `{"command":"ls -la src"}`, agent.Permission{Tool: "Bash", Detail: "ls -la src", Scope: "ls"}},
		{"Write", `{"file_path":"/src/app/x.go"}`, agent.Permission{Tool: "Write", Detail: "/src/app/x.go", Scope: "/src/app/"}},
		{"Write", `{"file_path":"/home/me/.zshrc"}`, agent.Permission{Tool: "Write", Detail: "/home/me/.zshrc"}},
		{"Edit", `{"file_path":"/src/app-old/x.go"}`, agent.Permission{Tool: "Edit", Detail: "/src/app-old/x.go"}},
		{"WebFetch", `{"url":"https://go.dev/doc/x?y=1","prompt":"p"}`, agent.Permission{Tool: "WebFetch", Detail: "https://go.dev/doc/x?y=1", Scope: "go.dev"}},
		{"Grep", `{"pattern":"x"}`, agent.Permission{Tool: "Grep", Detail: "x", Scope: "Grep"}},
	} {
		if got := Ask(c.tool, json.RawMessage(c.input), "/src/app"); got != c.want {
			t.Errorf("Ask(%s, %s) = %+v, want %+v", c.tool, c.input, got, c.want)
		}
	}
}

// An "always" covers only what the person can judge from the card. A chained
// command, a destructive flag or an interpreter gets no "always": a rule for
// it would allow far more than the one call they saw.
func TestPermissionScopeOfBash(t *testing.T) {
	for cmd, want := range map[string]string{
		"git status":                   "git status",
		"git push origin main":         "git push",
		"git push --force origin main": "",
		"git reset --hard HEAD~1":      "",
		"git clean -fdx":               "",
		"git -c core.pager=x log":      "",
		"git":                          "git",
		"npm run build":                "npm run",
		"make":                         "make",
		"cat README.md":                "cat",
		"./run.sh fast":                "./run.sh",
		"go test ./... | tail":         "",
		"rm -rf build && make":         "",
		"sh -c 'make'":                 "",
		"env FOO=1 go test":            "",
		"FOO=1 go test":                "",
		"python3 x.py":                 "",
		"xargs rm":                     "",
		"rm build/x":                   "",
		"sudo make install":            "",
		"curl https://x.example":       "",
		"":                             "",
	} {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if got := Ask("Bash", in, "/src/app").Scope; got != want {
			t.Errorf("scope of %q = %q, want %q", cmd, got, want)
		}
	}
}

func TestHarnessOnlyDropsTheOtherTools(t *testing.T) {
	req := agent.Request{Prompt: "hi", Harness: agent.Harness{URL: "http://127.0.0.1:4242/mcp", Token: "tok"}}
	if got := New().args(req); slices.Contains(got, "--tools") || slices.Contains(got, "--strict-mcp-config") {
		t.Errorf("args = %q, want the agent's own tools for a session", got)
	}
	req.HarnessOnly = true
	got := New().args(req)
	if i := slices.Index(got, "--tools"); i < 0 || got[i+1] != "" || !slices.Contains(got, "--strict-mcp-config") {
		t.Errorf("args = %q, want --tools \"\" and --strict-mcp-config", got)
	}
}

// --- sessions that outlive a turn ---

type fakeProvider struct {
	*Provider
	script string
}

// fakeSession writes a claude that answers each prompt on stdin with a
// result, "slow" only when interrupted, and counts its starts in a file.
func fakeSession(t *testing.T, exitAfterTurn bool) (provider *fakeProvider, starts func() int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "starts")
	exit := ""
	if exitAfterTurn {
		exit = "exit 0"
	}
	body := fmt.Sprintf(`#!/bin/sh
echo x >> %q
n=0
while IFS= read -r line; do
  case "$line" in
  *control_request*) echo '{"type":"result","is_error":true}' ;;
  *'"slow"'*) ;;
  *) n=$((n+1)); echo "{\"type\":\"result\",\"result\":\"turn $n\",\"total_cost_usd\":0.$n}"; %s ;;
  esac
done
`, count, exit)
	script := filepath.Join(dir, "claude")
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	provider = &fakeProvider{Provider: NewProvider(), script: script}
	t.Cleanup(provider.Close)
	return provider, func() int {
		b, _ := os.ReadFile(count)
		return strings.Count(string(b), "x")
	}
}

func turn(t *testing.T, p *fakeProvider, ctx context.Context, req agent.Request) agent.Result {
	t.Helper()
	res, err := p.Agent(agent.Settings{Command: []string{p.script}}).Run(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestTheNextTurnUsesTheSameProcess: a turn must not pay for starting claude
// again.
func TestTheNextTurnUsesTheSameProcess(t *testing.T) {
	p, starts := fakeSession(t, false)
	req := agent.Request{Prompt: "hi", Conversation: "c1"}
	first := turn(t, p, context.Background(), req)
	req.Resume = true
	second := turn(t, p, context.Background(), req)
	if first.Text != "turn 1" || second.Text != "turn 2" || starts() != 1 {
		t.Fatalf("texts %q %q, %d starts; want both turns from one process", first.Text, second.Text, starts())
	}
	// Claude counts the cost from the process start.
	if math.Abs(second.Cost-0.1) > 1e-9 {
		t.Errorf("second turn cost %v, want 0.1", second.Cost)
	}
}

func TestAStoppedTurnKeepsTheProcess(t *testing.T) {
	p, starts := fakeSession(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	res := turn(t, p, ctx, agent.Request{Prompt: "slow", Conversation: "c1"})
	if d := time.Since(begin); d > 2*time.Second || res.ExitCode == 0 {
		t.Fatalf("stopped turn took %v, exit %d", d, res.ExitCode)
	}
	if res := turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true}); res.Text != "turn 1" || starts() != 1 {
		t.Fatalf("next turn %q after %d starts, want the same process", res.Text, starts())
	}
}

func TestATurnThatClaudeIgnoresIsKilled(t *testing.T) {
	old := interruptWait
	interruptWait = 100 * time.Millisecond
	t.Cleanup(func() { interruptWait = old })
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	res, err := New(script).Run(ctx, agent.Request{Prompt: "hi", Conversation: "c1"})
	if err != nil || res.ExitCode == 0 || time.Since(begin) > 3*time.Second {
		t.Fatalf("exit %d, err %v, after %v", res.ExitCode, err, time.Since(begin))
	}
}

func TestANewModelStartsANewProcess(t *testing.T) {
	p, starts := fakeSession(t, false)
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true, Model: "sonnet"})
	if starts() != 2 {
		t.Fatalf("%d starts, want 2", starts())
	}
}

// TestANewSystemPromptStartsANewProcess: a running process keeps the prompt
// it started with, so a changed prompt needs a new one.
func TestANewSystemPromptStartsANewProcess(t *testing.T) {
	p, starts := fakeSession(t, false)
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", SystemPrompt: "old"})
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true, SystemPrompt: "old"})
	if starts() != 1 {
		t.Fatalf("%d starts with the same prompt, want 1", starts())
	}
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true, SystemPrompt: "new"})
	if starts() != 2 {
		t.Fatalf("%d starts, want 2", starts())
	}
}

func TestAProcessThatEndedIsStartedAgain(t *testing.T) {
	p, starts := fakeSession(t, true)
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	time.Sleep(100 * time.Millisecond)
	res := turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true})
	if res.ExitCode != 0 || res.Text != "turn 1" || starts() != 2 {
		t.Fatalf("result %+v after %d starts, want a new process to take the turn", res, starts())
	}
}

func TestAnIdleProcessEnds(t *testing.T) {
	old := idleFor
	idleFor = 50 * time.Millisecond
	t.Cleanup(func() { idleFor = old })
	p, starts := fakeSession(t, false)
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	time.Sleep(200 * time.Millisecond)
	p.pool.mu.Lock()
	n := len(p.pool.sessions)
	p.pool.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d idle sessions after idleFor", n)
	}
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true})
	if starts() != 2 {
		t.Fatalf("%d starts, want 2", starts())
	}
}

// TestAnotherAgentOfTheKindTakesOverTheSession: :setlocal can move a session
// to another agent of the same kind. The old process must end, not wait for
// its idle time next to the new one.
func TestAnotherAgentOfTheKindTakesOverTheSession(t *testing.T) {
	p, starts := fakeSession(t, false)
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	old := p.pool.sessions["c1"]
	other := agent.Settings{Command: []string{p.script, "--other"}}
	if _, err := p.Agent(other).Run(context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.lines:
	case <-time.After(3 * time.Second):
		t.Fatal("the old process is still up")
	}
	if starts() != 2 {
		t.Fatalf("%d starts, want 2", starts())
	}
}

func TestModelsComeFromClaudeAndAreAskedOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	body := `#!/bin/sh
echo asked >> "` + dir + `/count"
read line
echo '{"type":"system","subtype":"init"}'
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"models","response":{"models":[{"value":"default","resolvedModel":"model-b-2","displayName":"Default (recommended)","description":"Use the default model","supportedEffortLevels":["low","high"]},{"value":"big","resolvedModel":"model-a-1","displayName":"Big","description":"Needs \u001b]8;;https://example.com/x\u0007the group\u001b]8;;\u0007 access"}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	a := New(script)
	got := a.Models(context.Background())
	want := []agent.Model{
		{Name: "default", Label: "Default (recommended)", Version: "model-b-2", Description: "Use the default model", Efforts: []string{"low", "high"}},
		{Name: "big", Label: "Big", Version: "model-a-1", Description: "Needs the group access"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v\nwant %+v", got, want)
	}
	a.Models(context.Background())
	if b, _ := os.ReadFile(filepath.Join(dir, "count")); strings.Count(string(b), "asked") != 1 {
		t.Fatalf("claude asked %d times, want once", strings.Count(string(b), "asked"))
	}
}

func TestModelsFallBackToTheAliasesWhenClaudeFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := New(script).Models(context.Background())
	if len(got) != 3 || got[0].Name != "opus" {
		t.Fatalf("models = %+v, want the aliases", got)
	}
}

// TestImagesGoAsContentBlocks: images go in-band on stdin.
func TestImagesGoAsContentBlocks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := t.TempDir()
	script, input := filepath.Join(dir, "claude"), filepath.Join(dir, "input")
	body := "#!/bin/sh\nhead -n 1 > " + input + "\necho '{\"type\":\"result\",\"result\":\"seen\",\"is_error\":false}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\npicture")
	_, err := New(script).Run(context.Background(), agent.Request{
		Prompt: "what is in [image 1]?",
		Images: []agent.Image{{Type: "image/png", Data: png}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(input)
	var got struct {
		Message struct {
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      []byte `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("stdin %q: %v", raw, err)
	}
	c := got.Message.Content
	if len(c) != 2 || c[0].Type != "image" || c[0].Source.Type != "base64" || c[0].Source.MediaType != "image/png" ||
		string(c[0].Source.Data) != string(png) || c[1].Type != "text" || c[1].Text != "what is in [image 1]?" {
		t.Fatalf("content = %+v, want the image then the text", c)
	}
}

func TestTaskToolsChangeTheTodoList(t *testing.T) {
	_, got := feed(t, []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu1","name":"TaskCreate","input":{"subject":"Write the parser","description":"d","activeForm":"Writing"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":"Task #1 created successfully: Write the parser"}]},"tool_use_result":{"task":{"id":"1","subject":"Write the parser"}}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu2","name":"TaskUpdate","input":{"taskId":"1","status":"in_progress"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu3","name":"TaskUpdate","input":{"taskId":"1","status":"completed","subject":"Write the lexer"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu4","name":"TaskUpdate","input":{"taskId":"2","status":"deleted"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu5","name":"Agent","input":{"prompt":"p"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu5","content":"done"}]},"tool_use_result":{"task":{"id":"9","subject":"not a todo"}}}`,
	})
	var todos []agent.Event
	for _, e := range got {
		if e.Kind == agent.KindTodo {
			todos = append(todos, e)
		}
	}
	want := []agent.Event{
		{Kind: agent.KindTodo, ID: "1", Text: "Write the parser", State: agent.TodoPending},
		{Kind: agent.KindTodo, ID: "1", State: agent.TodoActive},
		{Kind: agent.KindTodo, ID: "1", Text: "Write the lexer", State: agent.TodoDone},
		{Kind: agent.KindTodo, ID: "2", State: agent.TodoRemoved},
	}
	if !reflect.DeepEqual(todos, want) {
		t.Fatalf("todo events = %+v\nwant %+v", todos, want)
	}
	// The live tool row names the task, not its id.
	var details []string
	for _, e := range got {
		if e.Kind == agent.KindToolStart && e.Tool == "TaskUpdate" {
			details = append(details, e.Detail)
		}
	}
	if want := []string{"Write the parser", "Write the lexer", ""}; !slices.Equal(details, want) {
		t.Fatalf("TaskUpdate details = %q, want %q", details, want)
	}
}

func TestTodoToolsAreOn(t *testing.T) {
	if !slices.Contains(env, "CLAUDE_CODE_ENABLE_TODO_TOOLS=1") {
		t.Fatalf("env = %v: under --print Claude keeps no todo list without it", env)
	}
}

// TestTheReplyStreamsAsTextSoFar: with partial messages on, each text delta
// becomes the reply so far, and the whole message still comes as the text.
// A subagent's deltas and a tool call's input are not the reply.
func TestTheReplyStreamsAsTextSoFar(t *testing.T) {
	delta := func(text string, parent string) string {
		p := "null"
		if parent != "" {
			p = `"` + parent + `"`
		}
		return `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + text + `"}},"parent_tool_use_id":` + p + `}`
	}
	_, got := feed(t, []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"role":"assistant","content":[]}},"parent_tool_use_id":null}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"parent_tool_use_id":null}`,
		delta("Tea is", ""),
		delta(" one", ""),
		delta("a subagent says", "toolu_1"),
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"pa"}},"parent_tool_use_id":null}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Tea is one."}]}}`,
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0},"parent_tool_use_id":null}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"role":"assistant","content":[]}},"parent_tool_use_id":null}`,
		delta("Next", ""),
	})
	var kinds []string
	for _, e := range got {
		kinds = append(kinds, e.Kind.String()+":"+e.Text)
	}
	want := []string{"text delta:Tea is", "text delta:Tea is one", "text:Tea is one.", "text delta:Next"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("events = %q, want %q", kinds, want)
	}
}

func TestArgsAskForPartialMessages(t *testing.T) {
	if got := strings.Join(New().args(agent.Request{Prompt: "hi"}), " "); !strings.Contains(got, "--include-partial-messages") {
		t.Errorf("args = %q, want --include-partial-messages", got)
	}
}

// An older claude without partial messages still runs, without the stream.
func TestAnOlderClaudeRunsWithoutThePartialMessagesFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	script := filepath.Join(t.TempDir(), "claude")
	body := `#!/bin/sh
case "$*" in
*--include-partial-messages*) echo "error: unknown option '--include-partial-messages'" >&2; exit 1 ;;
*) echo '{"type":"result","result":"ok","is_error":false}' ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := New(script).Run(context.Background(), agent.Request{Prompt: "hi", Conversation: "abc", Resume: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Text != "ok" {
		t.Fatalf("result = %+v, want the turn run without the flag", res)
	}
}

// --- background work ---

// bgSession writes a claude that starts a background task on each prompt,
// ends the turn, and after the task ends starts a turn of its own, as
// claude 2.1 does.
func bgSession(t *testing.T, after string) (provider *fakeProvider, starts func() int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "starts")
	body := fmt.Sprintf(`#!/bin/sh
echo x >> %q
while IFS= read -r line; do
  case "$line" in
  *control_request*) echo '{"type":"result","is_error":true}' ;;
  *)
    echo '{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash"}]}'
    echo '{"type":"result","result":"started"}'
    ( sleep %s
      echo '{"type":"system","subtype":"task_notification","task_id":"b1","status":"completed"}'
      echo '{"type":"system","subtype":"background_tasks_changed","tasks":[]}'
      echo '{"type":"system","subtype":"init","model":"m"}'
      echo '{"type":"assistant","message":{"content":[{"type":"text","text":"the tests passed"}]}}'
      echo '{"type":"result","result":"the tests passed"}' ) &
    ;;
  esac
done
`, count, after)
	script := filepath.Join(dir, "claude")
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	provider = &fakeProvider{Provider: NewProvider(), script: script}
	t.Cleanup(provider.Close)
	return provider, func() int {
		b, _ := os.ReadFile(count)
		return strings.Count(string(b), "x")
	}
}

func TestATurnSaysWhatRunsInTheBackground(t *testing.T) {
	p, _ := bgSession(t, "5")
	var counts []int
	res := turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", OnEvent: func(e agent.Event) {
		if e.Kind == agent.KindBackground {
			counts = append(counts, e.Background)
		}
	}})
	if res.Text != "started" || res.Background != 1 || !slices.Equal(counts, []int{1}) {
		t.Fatalf("result %q, background %d, events %v; want 1 task in the background", res.Text, res.Background, counts)
	}
}

// TestFollowGetsClaudesOwnTurn: when the background work ends, claude starts
// a turn by itself. Its reply belongs to that turn, not to the next prompt.
func TestFollowGetsClaudesOwnTurn(t *testing.T) {
	p, starts := bgSession(t, "0.3")
	req := agent.Request{Prompt: "hi", Conversation: "c1"}
	turn(t, p, context.Background(), req)
	var counts []int
	follow := agent.Request{Follow: true, Conversation: "c1", Resume: true, OnEvent: func(e agent.Event) {
		if e.Kind == agent.KindBackground {
			counts = append(counts, e.Background)
		}
	}}
	res := turn(t, p, context.Background(), follow)
	if res.Text != "the tests passed" || res.Background != 0 || !slices.Equal(counts, []int{0}) {
		t.Fatalf("follow %q, background %d, events %v", res.Text, res.Background, counts)
	}
	req.Resume = true
	if res := turn(t, p, context.Background(), req); res.Text != "started" || starts() != 1 {
		t.Fatalf("next turn %q after %d starts, want its own reply from the same process", res.Text, starts())
	}
}

// TestAStoppedFollowLeavesTheWork: a message from the person stops the wait,
// not claude or its background work.
func TestAStoppedFollowLeavesTheWork(t *testing.T) {
	p, starts := bgSession(t, "5")
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	res := turn(t, p, ctx, agent.Request{Follow: true, Conversation: "c1", Resume: true})
	if d := time.Since(begin); d > time.Second || res.ExitCode != 0 || res.Background != 1 {
		t.Fatalf("stopped follow after %v: %+v", d, res)
	}
	if res := turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1", Resume: true}); res.Text != "started" || starts() != 1 {
		t.Fatalf("next turn %q after %d starts, want the same process", res.Text, starts())
	}
}

func TestFollowWithoutASessionReturns(t *testing.T) {
	p, starts := bgSession(t, "5")
	res := turn(t, p, context.Background(), agent.Request{Follow: true, Conversation: "c1", Resume: true})
	if res.ExitCode != 0 || res.Text != "" || res.Background != 0 || starts() != 0 {
		t.Fatalf("follow with no session: %+v after %d starts", res, starts())
	}
}

// TestAnIdleProcessWithBackgroundWorkStays: ending the process would end
// the work.
func TestAnIdleProcessWithBackgroundWorkStays(t *testing.T) {
	old := idleFor
	idleFor = 50 * time.Millisecond
	t.Cleanup(func() { idleFor = old })
	p, _ := bgSession(t, "5")
	turn(t, p, context.Background(), agent.Request{Prompt: "hi", Conversation: "c1"})
	time.Sleep(200 * time.Millisecond)
	p.pool.mu.Lock()
	n := len(p.pool.sessions)
	p.pool.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d idle sessions, want the one with background work kept", n)
	}
}

// TestToolsRunFixture replays a recorded run (testdata/record-tools.sh): a
// subagent writes and edits a file, then the main agent edits it and runs
// Bash twice, once failing.
func TestToolsRunFixture(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "tools-run.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	done := map[string]agent.Event{}
	failed := map[string]string{}
	acc := &accumulator{onEvent: func(e agent.Event) {
		switch e.Kind {
		case agent.KindToolDone:
			done[e.ID] = e
		case agent.KindToolFailed:
			failed[e.ID] = e.Text
		}
	}}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		acc.consume(sc.Bytes())
	}
	const file = "/tmp/nhtools/notes.md"
	for _, c := range []struct {
		name, id, output string
		hunks            []agent.Hunk
	}{
		{"subagent Write", "toolu_01RVkkdkQLi8dzgNNK6pDtvW", "", []agent.Hunk{{NewStart: 1, NewLines: 3, Lines: []string{"+one", "+two", "+three"}}}},
		{"subagent Edit, no patch in the stream", "toolu_01MzWRvQss26oA4QHY31LpGa", "", []agent.Hunk{{OldLines: 1, NewLines: 1, Lines: []string{"-two", "+TWO"}}}},
		{"Edit", "toolu_01SuGvQzbG7b815Rc8fFE1N9", "", []agent.Hunk{{OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3, Lines: []string{" one", " TWO", "-three", "+THREE"}}}},
		{"Bash", "toolu_01KYaAisrEbdktm2ccEiPd8J", "ONE\nTWO\nTHREE\n", nil},
		{"failed Bash", "toolu_01MEQk8aZd1PcuxHrkjkLH9L", "Exit code 3\nfailing", nil},
	} {
		e, ok := done[c.id]
		if !ok {
			t.Errorf("%s: no tool done event", c.name)
			continue
		}
		if c.output != "" && !strings.HasPrefix(e.Output, c.output) {
			t.Errorf("%s: output %q, want it to start with %q", c.name, e.Output, c.output)
		}
		if c.hunks != nil && (e.File != file || !reflect.DeepEqual(e.Hunks, c.hunks)) {
			t.Errorf("%s: file %q hunks %+v, want %q %+v", c.name, e.File, e.Hunks, file, c.hunks)
		}
		if c.hunks == nil && (e.File != "" || e.Hunks != nil) {
			t.Errorf("%s: file %q hunks %+v, want none", c.name, e.File, e.Hunks)
		}
	}
	if failed["toolu_01MEQk8aZd1PcuxHrkjkLH9L"] != "Exit code 3" {
		t.Errorf("failed Bash mark = %q, want Exit code 3", failed["toolu_01MEQk8aZd1PcuxHrkjkLH9L"])
	}
}

// TestASubagentsRecordsAreNotTheSessions: a subagent's text, tool calls and
// usage belong to it, not to the session that started it, and its task
// records tell how it goes.
func TestASubagentsRecordsAreNotTheSessions(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "tools-run.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const agentCall = "toolu_01Hnpr8sAvudWYY3dHZvgATH"
	var subs []agent.Subagent
	parents := map[string]string{}
	acc := &accumulator{onEvent: func(e agent.Event) {
		switch e.Kind {
		case agent.KindAssistantText:
			if e.Parent == "" && strings.Contains(e.Text, "Both steps are complete") {
				t.Errorf("the subagent's text is the session's reply: %q", e.Text)
			}
		case agent.KindToolStart, agent.KindToolDone:
			parents[e.ID] = e.Parent
		case agent.KindSubagent:
			if e.ID != agentCall || e.Subagent == nil {
				t.Fatalf("subagent event %+v, want one for %s", e, agentCall)
			}
			subs = append(subs, *e.Subagent)
		}
	}}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		acc.consume(sc.Bytes())
	}
	for id, want := range map[string]string{
		"toolu_01RVkkdkQLi8dzgNNK6pDtvW": agentCall, // the subagent's Write
		"toolu_01MzWRvQss26oA4QHY31LpGa": agentCall, // the subagent's Edit
		agentCall:                        "",
		"toolu_01SuGvQzbG7b815Rc8fFE1N9": "",
	} {
		if got := parents[id]; got != want {
			t.Errorf("%s: parent %q, want %q", id, got, want)
		}
	}
	if acc.tools != 4 {
		t.Errorf("the session made %d tool calls, want 4: Agent, Edit and two Bash", acc.tools)
	}
	if len(subs) < 4 {
		t.Fatalf("%d subagent events, want start, two progress and the end", len(subs))
	}
	first, last := subs[0], subs[len(subs)-1]
	if first.Name != "Create and edit notes.md" || first.Type != "general-purpose" || !strings.HasPrefix(first.Prompt, "Do exactly two things") ||
		first.State != agent.SubagentRunning || !first.Background {
		t.Errorf("start = %+v", first)
	}
	if subs[1].Doing != "Writing notes.md" || subs[1].Tools != 1 || subs[2].Doing != "Editing notes.md" || subs[2].Tools != 2 {
		t.Errorf("progress = %+v, %+v", subs[1], subs[2])
	}
	if last.State != agent.SubagentDone || last.Summary != "Both steps are complete." || last.Tools != 2 || last.Name != first.Name {
		t.Errorf("end = %+v", last)
	}
	if last.Started.IsZero() || last.Ended.Before(last.Started) {
		t.Errorf("times: started %v, ended %v", last.Started, last.Ended)
	}
}

// TestASubagentEndsInALaterTurn: a background subagent outlives the turn
// that started it, so its end comes in the next turn of the same session.
func TestASubagentEndsInALaterTurn(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "tools-run.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var last *agent.Subagent
	on := func(e agent.Event) {
		if e.Kind == agent.KindSubagent {
			last = e.Subagent
		}
	}
	s := &session{}
	acc := &accumulator{onEvent: on, book: s.subagentBook()}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		acc.consume(sc.Bytes())
		if strings.Contains(sc.Text(), `"subtype":"task_started"`) {
			acc = &accumulator{onEvent: on, book: s.subagentBook()}
		}
	}
	if last == nil || last.State != agent.SubagentDone || last.Name != "Create and edit notes.md" {
		t.Fatalf("last subagent event %+v, want it done in the later turn", last)
	}
}

// TestASubagentsHandbackIsItsReport: the report comes as the subagent's
// SubagentHandback call, and the notification then only points to it.
func TestASubagentsHandbackIsItsReport(t *testing.T) {
	_, got := feed(t, []string{
		`{"type":"system","subtype":"task_started","task_id":"t1","tool_use_id":"a1","description":"Read go.mod","subagent_type":"general-purpose","is_backgrounded":true,"spawn_depth":1}`,
		`{"type":"assistant","parent_tool_use_id":"a1","message":{"content":[{"type":"tool_use","id":"h1","name":"SubagentHandback","input":{"report":"go.mod declares module demo.\nNo dependencies."}}]}}`,
		`{"type":"system","subtype":"task_notification","task_id":"t1","tool_use_id":"a1","status":"completed","summary":"This agent's report was delivered to you as a message.","summary_is_report":false}`,
	})
	var texts []string
	var last *agent.Subagent
	for _, e := range got {
		switch {
		case e.Kind == agent.KindToolStart && e.Tool == "SubagentHandback":
			t.Error("the handback shows as a tool call")
		case e.Kind == agent.KindAssistantText && e.Parent == "a1":
			texts = append(texts, e.Text)
		case e.Kind == agent.KindSubagent:
			last = e.Subagent
		}
	}
	const report = "go.mod declares module demo.\nNo dependencies."
	if len(texts) != 1 || texts[0] != report {
		t.Errorf("the subagent's texts = %q, want its report", texts)
	}
	if last == nil || last.State != agent.SubagentDone || last.Summary != report {
		t.Fatalf("end = %+v, want done with the report", last)
	}
}

// TestASubagentsRecordIsNotATurn: while the server follows background work,
// a subagent's message is not the agent starting a turn.
func TestASubagentsRecordIsNotATurn(t *testing.T) {
	acc, _ := feed(t, []string{
		`{"type":"assistant","parent_tool_use_id":"a1","message":{"content":[{"type":"text","text":"reading"}]}}`,
	})
	if acc.turned {
		t.Fatal("a subagent's record counts as the agent's turn")
	}
}
