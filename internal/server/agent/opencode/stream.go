package opencode

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/shared/linediff"
	"github.com/MahammadAgayev/neoharness/internal/shared/oneline"
)

// accumulator folds a turn's session/update notifications into events and
// a Result.
type accumulator struct {
	onEvent func(agent.Event)
	// partial is the text so far of the message the model writes now; text
	// the last message it finished.
	partial, text string
	tools         map[string]*tool
	count         int
	commands      []string
	commandHelp   map[string]string
	todos         []string
	context       int
	window        int
	inTurn        bool
	// work is what the turn left running in the background, by id.
	work map[string]time.Time
	// cost is opencode's running total for the session, when it said one.
	cost     float64
	costSeen bool
}

type tool struct {
	name    string
	started bool
}

func newAccumulator(onEvent func(agent.Event)) *accumulator {
	return &accumulator{onEvent: onEvent, tools: map[string]*tool{}, work: map[string]time.Time{}}
}

type update struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Status        string          `json:"status"`
	RawInput      json.RawMessage `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Locations     []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Entries []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
	AvailableCommands []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"availableCommands"`
	Used int `json:"used"`
	Size int `json:"size"`
	Cost *struct {
		Amount float64 `json:"amount"`
	} `json:"cost"`
	Meta struct {
		Compaction struct {
			ID     string `json:"messageId"`
			Status string `json:"status"`
		} `json:"opencode/compaction"`
	} `json:"_meta"`
}

// note takes a notification from the agent.
func (a *accumulator) note(m message) {
	if m.Method != "session/update" {
		return
	}
	var p struct {
		Update json.RawMessage `json:"update"`
	}
	if json.Unmarshal(m.Params, &p) == nil {
		a.consume(p.Update)
	}
}

func (a *accumulator) consume(raw json.RawMessage) {
	var u update
	if json.Unmarshal(raw, &u) != nil {
		return
	}
	switch u.SessionUpdate {
	case "agent_message_chunk":
		var c struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(u.Content, &c) == nil && c.Type == "text" && c.Text != "" {
			a.partial += c.Text
			a.emit(agent.Event{Kind: agent.KindTextDelta, Text: a.partial})
		}
	case "tool_call", "tool_call_update":
		a.tool(u)
	case "plan":
		a.plan(u)
	case "usage_update":
		a.context, a.window = u.Used, u.Size
		if u.Cost != nil {
			a.cost, a.costSeen = u.Cost.Amount, true
		}
	case "session_info_update":
		// Resuming can replay compactions already in the conversation.
		if a.inTurn && u.Meta.Compaction.Status == "completed" {
			a.flush()
			a.emit(agent.Event{Kind: agent.KindCompacted, ID: u.Meta.Compaction.ID})
		}
	case "available_commands_update":
		a.commands, a.commandHelp = a.commands[:0], map[string]string{}
		for _, c := range u.AvailableCommands {
			if terminalCommands[c.Name] != "" {
				continue
			}
			a.commands = append(a.commands, c.Name)
			if d := oneline.First(c.Description); d != "" {
				a.commandHelp[c.Name] = d
			}
		}
	}
}

// flush ends the message the model wrote: a tool call or the turn's end
// follows it.
func (a *accumulator) flush() {
	if strings.TrimSpace(a.partial) != "" {
		a.text = a.partial
		a.emit(agent.Event{Kind: agent.KindAssistantText, Text: a.partial})
	}
	a.partial = ""
}

func (a *accumulator) tool(u update) {
	t := a.tools[u.ToolCallID]
	if t == nil {
		a.flush()
		t = &tool{name: u.Name}
		a.tools[u.ToolCallID] = t
	}
	if t.name == "" {
		t.name = u.Name
	}
	if t.name == "" {
		t.name = u.Title
	}
	done := u.Status == "completed" || u.Status == "failed"
	// The first record of a call often has no input yet; the start waits
	// for one that says what the call does.
	if d := inputDetail(u.RawInput); !t.started && (d != "" || done) {
		t.started = true
		a.count++
		name := t.name
		if m := mcpCall.FindStringSubmatch(d); m != nil {
			name = "mcp__" + m[1] + "__" + m[2]
		}
		a.emit(agent.Event{Kind: agent.KindToolStart, Tool: name, ID: u.ToolCallID, Detail: d})
	}
	switch u.Status {
	case "completed":
		e := agent.Event{Kind: agent.KindToolDone, ID: u.ToolCallID, Output: contentText(u.Content)}
		e.File, e.Hunks = change(u)
		a.emit(e)
		if id := backgroundID(u.RawOutput); id != "" {
			a.work[id] = time.Now()
		}
	case "failed":
		a.emit(agent.Event{Kind: agent.KindToolFailed, ID: u.ToolCallID, Text: oneline.First(contentText(u.Content))})
	}
}

// backgroundID is the shell or the subagent's session that a finished call left
// running; empty when it left none.
func backgroundID(raw json.RawMessage) string {
	var out struct {
		Metadata struct {
			Status    string `json:"status"`
			ShellID   string `json:"shellID"`
			SessionID string `json:"sessionID"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Metadata.Status != "running" {
		return ""
	}
	return cmp.Or(out.Metadata.ShellID, out.Metadata.SessionID)
}

// plan replaces the todo list: opencode sends all of it each time.
func (a *accumulator) plan(u update) {
	seen := map[string]bool{}
	for _, e := range u.Entries {
		state := agent.TodoPending
		switch e.Status {
		case "in_progress":
			state = agent.TodoActive
		case "completed":
			state = agent.TodoDone
		}
		seen[e.Content] = true
		a.emit(agent.Event{Kind: agent.KindTodo, ID: e.Content, Text: e.Content, State: state})
	}
	for _, old := range a.todos {
		if !seen[old] {
			a.emit(agent.Event{Kind: agent.KindTodo, ID: old, State: agent.TodoRemoved})
		}
	}
	a.todos = a.todos[:0]
	for _, e := range u.Entries {
		a.todos = append(a.todos, e.Content)
	}
}

func (a *accumulator) emit(e agent.Event) {
	if a.onEvent != nil {
		e.Tokens = a.context
		a.onEvent(e)
	}
}

// mcpCall finds an MCP tool in the code of opencode's execute tool, which
// calls MCP tools as tools.<server>.<tool>(…).
var mcpCall = regexp.MustCompile(`\btools\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)\(`)

// inputDetail picks the argument worth showing from a tool's input: what
// it runs, reads, writes or looks for. Not cwd: every call has one.
func inputDetail(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "path", "filePath", "file_path", "url", "pattern", "query", "code"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.Join(strings.Fields(s), " ")
		}
	}
	return ""
}

// contentText joins the text blocks of a tool call's content.
func contentText(raw json.RawMessage) string {
	var blocks []struct {
		Type    string `json:"type"`
		Content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "content" && b.Content.Type == "text" {
			parts = append(parts, b.Content.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// change is the file a call changed and how: from the patch opencode
// reports, else from the diff block's old and new text.
func change(u update) (string, []agent.Hunk) {
	var blocks []struct {
		Type    string  `json:"type"`
		Path    string  `json:"path"`
		OldText *string `json:"oldText"`
		NewText string  `json:"newText"`
	}
	_ = json.Unmarshal(u.Content, &blocks)
	for _, b := range blocks {
		if b.Type != "diff" {
			continue
		}
		var out struct {
			Metadata struct {
				Files []struct {
					Patch string `json:"patch"`
				} `json:"files"`
			} `json:"metadata"`
		}
		_ = json.Unmarshal(u.RawOutput, &out)
		if f := out.Metadata.Files; len(f) == 1 {
			if h := patchHunks(f[0].Patch); len(h) > 0 {
				return b.Path, h
			}
		}
		old := ""
		if b.OldText != nil {
			old = *b.OldText
		}
		return b.Path, textHunks(old, b.NewText)
	}
	return "", nil
}

// patchHunks reads the hunks of a unified diff.
func patchHunks(patch string) []agent.Hunk {
	var out []agent.Hunk
	for _, l := range strings.Split(patch, "\n") {
		if strings.HasPrefix(l, "@@") {
			f := strings.Fields(l)
			if len(f) < 3 {
				return nil
			}
			var h agent.Hunk
			h.OldStart, h.OldLines = hunkRange(f[1])
			h.NewStart, h.NewLines = hunkRange(f[2])
			out = append(out, h)
			continue
		}
		if len(out) == 0 || l == "" {
			continue
		}
		switch l[0] {
		case ' ', '-', '+':
			out[len(out)-1].Lines = append(out[len(out)-1].Lines, l)
		}
	}
	return out
}

// hunkRange reads "-12,3" or "+5": a start line and a count, 1 by default.
func hunkRange(s string) (start, n int) {
	s = strings.TrimLeft(s, "-+")
	a, b, found := strings.Cut(s, ",")
	start, _ = strconv.Atoi(a)
	n = 1
	if found {
		n, _ = strconv.Atoi(b)
	}
	return start, n
}

// textHunks is one hunk over the whole file, for a change that came
// without a patch.
func textHunks(old, new string) []agent.Hunk {
	ops := linediff.Lines(splitLines(old), splitLines(new))
	h := agent.Hunk{OldStart: 1, NewStart: 1}
	if old == "" {
		h.OldStart = 0
	}
	for _, op := range ops {
		h.Lines = append(h.Lines, string(op.Kind)+op.Text)
		if op.Kind != '+' {
			h.OldLines++
		}
		if op.Kind != '-' {
			h.NewLines++
		}
	}
	return []agent.Hunk{h}
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
