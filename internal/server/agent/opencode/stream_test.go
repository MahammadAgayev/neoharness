package opencode

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

// opencode calls MCP tools from code in its execute tool. The call shows as
// the MCP tool it runs; code that runs none shows as execute.
func TestMCPCallsThroughExecute(t *testing.T) {
	var got []agent.Event
	acc := newAccumulator(func(e agent.Event) { got = append(got, e) })
	acc.consume(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"a","name":"execute","title":"execute","kind":"other","status":"pending","rawInput":{}}`))
	acc.consume(json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"in_progress","rawInput":{"code":"return await tools.neoharness.whoami();"}}`))
	acc.consume(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"b","name":"execute","title":"execute","kind":"other","status":"pending","rawInput":{}}`))
	acc.consume(json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"b","status":"in_progress","rawInput":{"code":"const r = await search({ query: \"whoami\" });\nreturn r;"}}`))
	want := []agent.Event{
		{Kind: agent.KindToolStart, Tool: "mcp__neoharness__whoami", ID: "a", Detail: "return await tools.neoharness.whoami();"},
		{Kind: agent.KindToolStart, Tool: "execute", ID: "b", Detail: `const r = await search({ query: "whoami" }); return r;`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v\nwant %+v", got, want)
	}
}

// Native commands are offered by the server, rather than sent over ACP.
func TestCommandsLeaveOutWhatOnlyItsScreenRuns(t *testing.T) {
	acc := newAccumulator(func(agent.Event) {})
	acc.consume(json.RawMessage(`{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"init","description":"guided AGENTS.md setup"},{"name":"goal"},{"name":"automation"},{"name":"review"}]}`))
	if want := []string{"init", "review"}; !reflect.DeepEqual(acc.commands, want) {
		t.Errorf("commands = %v, want %v", acc.commands, want)
	}
	if want := map[string]string{"init": "guided AGENTS.md setup"}; !reflect.DeepEqual(acc.commandHelp, want) {
		t.Errorf("help = %v, want %v", acc.commandHelp, want)
	}
}

// opencode sends the whole plan each time; an entry that is gone is removed.
func TestPlanIsTheTodoList(t *testing.T) {
	var got []agent.Event
	acc := newAccumulator(func(e agent.Event) { got = append(got, e) })
	acc.consume(json.RawMessage(`{"sessionUpdate":"plan","entries":[{"content":"a","status":"in_progress"},{"content":"b","status":"pending"}]}`))
	acc.consume(json.RawMessage(`{"sessionUpdate":"plan","entries":[{"content":"a","status":"completed"}]}`))
	want := []agent.Event{
		{Kind: agent.KindTodo, ID: "a", Text: "a", State: agent.TodoActive},
		{Kind: agent.KindTodo, ID: "b", Text: "b", State: agent.TodoPending},
		{Kind: agent.KindTodo, ID: "a", Text: "a", State: agent.TodoDone},
		{Kind: agent.KindTodo, ID: "b", State: agent.TodoRemoved},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v\nwant %+v", got, want)
	}
}

func TestHunks(t *testing.T) {
	got := patchHunks("Index: x\n--- x\n+++ x\n@@ -3 +3,2 @@\n a\n-b\n+c\n+d\n@@ -10,2 +11,2 @@ func f\n x\n-y\n+z\n")
	want := []agent.Hunk{
		{OldStart: 3, OldLines: 1, NewStart: 3, NewLines: 2, Lines: []string{" a", "-b", "+c", "+d"}},
		{OldStart: 10, OldLines: 2, NewStart: 11, NewLines: 2, Lines: []string{" x", "-y", "+z"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("patchHunks = %+v", got)
	}
	if got := textHunks("", "a\nb\n"); !reflect.DeepEqual(got, []agent.Hunk{{NewStart: 1, NewLines: 2, Lines: []string{"+a", "+b"}}}) {
		t.Errorf("textHunks of a new file = %+v", got)
	}
}
