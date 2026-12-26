// Package claude adapts the Claude Code CLI to the agent.Agent interface.
//
// Claude nests tool calls inside assistant message content rather than
// emitting a separate tool event, and ends with a single `result` record
// carrying the final text and an error flag. Both are handled here so that
// nothing above this package has to know which CLI ran.
package claude

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/agentproc"
)

// Agent runs turns through the Claude Code CLI.
type Agent struct {
	// Command is the binary and any leading arguments. On some setups claude is
	// reached through a wrapper that injects credentials — `authwrap agent run
	// claude` — so this cannot be a constant.
	Command []string

	pool *agentproc.Pool[*session]
	// oldCLI is a claude from before --system-prompt-snapshot or
	// --include-partial-messages.
	oldCLI bool
}

// New returns an Agent driving the given command, defaulting to `claude`.
func New(command ...string) *Agent {
	if len(command) == 0 {
		command = []string{"claude"}
	}
	return &Agent{Command: command, pool: agentproc.NewPool[*session]()}
}

// Provider makes claude agents. Its agents share the sessions it keeps
// between turns.
type Provider struct {
	pool *agentproc.Pool[*session]
}

func NewProvider() *Provider { return &Provider{pool: agentproc.NewPool[*session]()} }

// Agent runs s.Command; empty means `claude`.
func (p *Provider) Agent(s agent.Settings) agent.Agent {
	a := New(s.Command...)
	a.pool = p.pool
	return a
}

// Close ends the sessions.
func (p *Provider) Close() { p.pool.Close() }


const (
	// harnessTools is how Claude names the neoharness server's MCP tools.
	harnessTools = "mcp__neoharness__"
	// permissionTool is the harness tool Claude asks before a tool call it
	// may not make on its own.
	permissionTool = harnessTools + "permission_prompt"
	// permissionMode is Claude's auto mode: it decides what is safe on its
	// own, and asks permissionTool only for the rest.
	permissionMode = "auto"
)

// env keeps Claude from giving up on a permission prompt while the person is
// away from the keyboard, and gives it a todo list, which --print leaves out.
var env = []string{"MCP_TOOL_TIMEOUT=86400000", "CLAUDE_CODE_ENABLE_TODO_TOOLS=1"}

// Efforts are the levels `claude --effort` takes.
func (a *Agent) Efforts() []string { return []string{"low", "medium", "high", "xhigh", "max"} }

// Run executes one turn.
func (a *Agent) Run(ctx context.Context, req agent.Request) (agent.Result, error) {
	res, err := a.run(ctx, req)
	// A turn stopped after claude created the session, but before it said
	// anything, leaves the caller thinking the session is new. Claude then
	// refuses the id on every later turn, so continue the session instead.
	if err == nil && res.ExitCode != 0 && req.Conversation != "" && !req.Resume &&
		strings.Contains(res.Stderr, "is already in use") {
		req.Resume = true
		return a.run(ctx, req)
	}
	if err == nil && res.ExitCode != 0 && !a.oldCLI && (strings.Contains(res.Stderr, "unknown option '--system-prompt-snapshot'") ||
		strings.Contains(res.Stderr, "unknown option '--include-partial-messages'")) {
		old := *a
		old.oldCLI = true
		return old.Run(ctx, req)
	}
	// A turn that failed before claude made the session, such as one before
	// login, can look started; claude's own files can also be gone.
	res.Lost = err == nil && res.ExitCode != 0 && req.Resume &&
		strings.Contains(res.Stderr+res.Text, "No conversation found with session ID")
	return res, err
}

func (a *Agent) run(ctx context.Context, req agent.Request) (agent.Result, error) {
	if req.Follow {
		return a.follow(ctx, req), nil
	}
	args := a.args(req)
	key := strings.Join(append(sessionArgs(args), req.Cwd), "\x00")
	if s, ok := a.pool.Take(req.Conversation, key); ok {
		// A session can die while it waits; then a new one takes the turn.
		if res, ok := a.turn(ctx, s, req, true); ok {
			return res, nil
		}
	}
	s, err := start(a.command(args, req.Cwd), key)
	if err != nil {
		return agent.Result{}, fmt.Errorf("starting %s: %w", args[0], err)
	}
	res, _ := a.turn(ctx, s, req, false)
	return res, nil
}

// turn runs one turn in s, and gives s back to the pool if it is still up.
// ok is false when a reused session had exited before it read anything.
func (a *Agent) turn(ctx context.Context, s *session, req agent.Request, reused bool) (res agent.Result, ok bool) {
	if reused {
		// What the session wrote between turns is not this turn's.
		s.Stderr.Take()
	}
	acc := &accumulator{onEvent: req.OnEvent, background: s.background, book: s.subagentBook()}
	// A failed write means the process is gone; the read below sees it.
	_ = s.prompt(req.Prompt, req.Images)
	read, exited := 0, false
	stopped, kill := ctx.Done(), (<-chan time.Time)(nil)
	for !acc.ended && !exited {
		select {
		case line, open := <-s.Lines():
			if !open {
				exited = true
				break
			}
			read++
			acc.consume(line)
		case <-stopped:
			// Claude ends the turn and keeps the process for the next one.
			stopped = nil
			_ = s.interrupt()
			kill = time.After(interruptWait)
		case <-kill:
			kill = nil
			s.Kill()
		}
	}
	if exited && reused && read == 0 {
		return agent.Result{}, false
	}
	return a.finish(s, req, acc, exited), true
}

// finish makes the result of a turn in s, and gives s back to the pool if
// it is still up.
func (a *Agent) finish(s *session, req agent.Request, acc *accumulator, exited bool) agent.Result {
	res := agent.Result{
		Text:       acc.text,
		Tools:      acc.tools,
		Tokens:     acc.tokens,
		Stderr:     agentproc.Trim(s.Stderr.Take(), agentproc.MaxStderr),
		Commands:   acc.commands,
		Model:      acc.model,
		Context:    acc.context,
		Background: acc.background,
	}
	for _, m := range acc.models {
		res.ContextWindow = max(res.ContextWindow, m.ContextWindow)
	}
	if acc.cost > 0 {
		res.Cost, s.cost = acc.cost-s.cost, acc.cost
	}
	switch {
	case exited && s.ExitCode() != 0:
		res.ExitCode = s.ExitCode()
	case acc.isError || exited && !acc.ended:
		// Claude reports a failed turn in the result record while still
		// exiting zero.
		res.ExitCode = 1
	}
	if exited {
		res.Background = 0
		s.Kill()
	} else {
		s.background = acc.background
		a.pool.Put(req.Conversation, s, idleFor)
	}
	return res
}

// followGrace is how long a follow waits, once no background work is left,
// for the turn claude starts by itself. Claude starts it at once.
var followGrace = 5 * time.Second

// follow waits in the conversation's session for its background work to
// end and for the turn claude then starts by itself.
func (a *Agent) follow(ctx context.Context, req agent.Request) agent.Result {
	s, ok := a.pool.Take(req.Conversation, "")
	if !ok {
		return agent.Result{}
	}
	s.Stderr.Take()
	acc := &accumulator{onEvent: req.OnEvent, background: s.background, book: s.subagentBook()}
	exited := false
	stopped, kill := ctx.Done(), (<-chan time.Time)(nil)
	grace := time.NewTimer(followGrace)
	defer grace.Stop()
	for !acc.ended && !exited {
		if acc.background > 0 || acc.turned {
			grace.Stop()
		} else {
			grace.Reset(followGrace)
		}
		select {
		case line, open := <-s.Lines():
			if !open {
				exited = true
				break
			}
			acc.consume(line)
		case <-grace.C:
			a.pool.Put(req.Conversation, s, idleFor)
			return agent.Result{}
		case <-stopped:
			stopped = nil
			if !acc.turned {
				// The person writes; their turn takes the session now.
				a.pool.Put(req.Conversation, s, idleFor)
				return agent.Result{Background: acc.background}
			}
			_ = s.interrupt()
			kill = time.After(interruptWait)
		case <-kill:
			kill = nil
			s.Kill()
		}
	}
	if exited && !acc.turned {
		s.Kill()
		return agent.Result{}
	}
	return a.finish(s, req, acc, exited)
}

// command runs claude with args in cwd.
func (a *Agent) command(args []string, cwd string) *exec.Cmd {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), env...)
	return cmd
}

// sessionArgs are the start arguments a running session must match to take
// a turn. The conversation flags differ between the first turn and the rest.
// A process keeps the system prompt it started with, so that one counts.
func sessionArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--session-id", "--resume":
			i++
		default:
			out = append(out, args[i])
		}
	}
	return out
}

func (a *Agent) args(req agent.Request) []string {
	args := append([]string{}, a.Command...)
	// --verbose is required for stream-json to emit anything per-event; without
	// it the stream carries only the final result.
	args = append(args, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	if !a.oldCLI {
		// The reply as it is written, for the person to read as it comes.
		args = append(args, "--include-partial-messages")
	}
	if h := req.Harness; h.URL != "" {
		cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"neoharness": map[string]any{
			"type":    "http",
			"url":     h.URL,
			"headers": map[string]string{"Authorization": "Bearer " + h.Token},
		}}})
		// No one can answer Claude's own question tool under -p; the
		// harness's ask asks the person instead.
		args = append(args, "--permission-prompt-tool", permissionTool, "--permission-mode", permissionMode,
			"--disallowedTools", "AskUserQuestion", "--mcp-config", string(cfg))
		if req.HarnessOnly {
			// No built-in tools and no MCP servers but ours. Without the
			// built-in ToolSearch, claude must load the harness tools up front.
			args = append(args, "--tools", "", "--strict-mcp-config")
		}
	}
	if req.Conversation != "" {
		if req.Resume {
			args = append(args, "--resume", req.Conversation)
		} else {
			// Only ever a fresh UUID the server made for the session: Claude
			// refuses a --session-id that already exists.
			args = append(args, "--session-id", req.Conversation)
		}
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	if req.SystemPrompt != "" {
		// Appended, not replaced: the role in the workspace is an overlay on a
		// working coding agent, not a replacement for one.
		args = append(args, "--append-system-prompt", req.SystemPrompt)
		if !a.oldCLI {
			// Else claude keeps a conversation's first prompt on every resume,
			// and a workspace outlives a version of its prompt.
			args = append(args, "--system-prompt-snapshot", "off")
		}
	}
	// The prompt goes on stdin, as a session's turns do.
	return args
}

// accumulator folds Claude's stream into a Result.
type accumulator struct {
	onEvent  func(agent.Event)
	text     string
	tools    int
	tokens   int
	isError  bool
	ended    bool // saw the result record
	said     bool // emitted assistant text this turn
	commands []string
	model    string
	context  int
	cost     float64
	models   map[string]modelUsage
	// creates holds the TaskCreate calls waiting for the id their result
	// gives the new item.
	creates map[string]bool
	// subjects are the todo items' names by id, for the tool row of a
	// TaskUpdate, whose input names the item only by its id.
	subjects map[string]string
	// book is the session's subagents, which outlive the turn that
	// started them.
	book *book
	// edits holds the input of Edit and Write calls until their result:
	// a subagent's result has no patch, so the change comes from the input.
	edits map[string]edit
	// partial is the text so far of the message the model writes now.
	partial string
	// background is how many background tasks run now; turned says the
	// model started a turn.
	background int
	turned     bool
}

// content is one block of a message.
type content struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	ID    string          `json:"id"`
	// A tool result, in a "user" record.
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Result    json.RawMessage `json:"content"`
}

type wire struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Message *struct {
		Content []content `json:"content"`
		Usage   *usage    `json:"usage"`
	} `json:"message"`
	// What a tool returned, as data, in a "user" record.
	// Raw, as a failed call has a string here and others an object.
	ToolUseResult json.RawMessage `json:"tool_use_result"`
	// Terminal record.
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
	Usage   *usage `json:"usage"`
	// A partial message, with --include-partial-messages. A subagent's
	// has the tool call that runs it as its parent.
	Event *struct {
		Type  string `json:"type"`
		Delta *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Parent *string `json:"parent_tool_use_id"`
	// The background tasks that run now.
	Tasks []json.RawMessage `json:"tasks"`
	// A subagent's task records: task_started, task_progress, task_updated
	// and task_notification. Only task_updated lacks tool_use_id.
	TaskID       string `json:"task_id"`
	ToolUseID    string `json:"tool_use_id"`
	Description  string `json:"description"`
	SubagentType string `json:"subagent_type"`
	Prompt       string `json:"prompt"`
	Backgrounded bool   `json:"is_backgrounded"`
	SpawnDepth   int    `json:"spawn_depth"`
	Status       string `json:"status"`
	Summary      string `json:"summary"`
	// SummaryIsReport says Summary is the report, not a note that it came
	// as the subagent's handback.
	SummaryIsReport bool      `json:"summary_is_report"`
	WrittenAt       time.Time `json:"written_at"`
	Patch           *struct {
		Status  string `json:"status"`
		EndTime int64  `json:"end_time"`
	} `json:"patch"`
	// Init record.
	Model            string   `json:"model"`
	SlashCommands    []string `json:"slash_commands"`
	TerminalCommands []string `json:"terminal_slash_commands"`
	// Terminal record.
	Cost       float64               `json:"total_cost_usd"`
	ModelUsage map[string]modelUsage `json:"modelUsage"`
}

type modelUsage struct {
	ContextWindow int `json:"contextWindow"`
}

type usage struct {
	// ToolUses is a subagent's count of tool calls, in its task records.
	ToolUses      int `json:"tool_uses"`
	Input         int `json:"input_tokens"`
	Output        int `json:"output_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
}

// total is the comparable number. Claude reports components rather than a
// total, and cache reads are real context the run paid to carry.
func (u *usage) total() int {
	if u == nil {
		return 0
	}
	return u.Input + u.Output + u.CacheCreation + u.CacheRead
}

func (a *accumulator) consume(line []byte) {
	var e wire
	if err := json.Unmarshal(line, &e); err != nil {
		// A process killed mid-write leaves a truncated final line.
		return
	}

	// A subagent's record is its work, not the agent starting a turn.
	if (e.Type != "system" || e.Subtype == "init") && e.Parent == nil {
		a.turned = true
	}
	switch e.Type {
	case "system":
		if e.Subtype == "background_tasks_changed" {
			a.background = len(e.Tasks)
			a.emit(agent.Event{Kind: agent.KindBackground, Background: a.background, Tokens: a.tokens})
		}
		if strings.HasPrefix(e.Subtype, "task_") {
			a.subagent(e)
		}
		if e.Subtype == "init" {
			a.model = e.Model
			// Terminal commands act on the interactive screen, which a
			// --print session does not have.
			a.commands = slices.DeleteFunc(e.SlashCommands, func(c string) bool {
				return slices.Contains(e.TerminalCommands, c)
			})
		}

	case "stream_event":
		if e.Event == nil || e.Parent != nil {
			return
		}
		switch d := e.Event.Delta; {
		case e.Event.Type == "message_start":
			a.partial = ""
		case e.Event.Type == "content_block_delta" && d != nil && d.Type == "text_delta" && d.Text != "":
			a.partial += d.Text
			a.emit(agent.Event{Kind: agent.KindTextDelta, Text: a.partial, Tokens: a.tokens})
		}

	case "assistant":
		if e.Message == nil {
			return
		}
		if e.Parent != nil {
			a.child(*e.Parent, e.Message.Content)
			return
		}
		if t := e.Message.Usage.total(); t > a.tokens {
			a.tokens = t
		}
		if t := e.Message.Usage.total(); t > 0 {
			a.context = t
		}
		var prose []string
		for _, c := range e.Message.Content {
			switch c.Type {
			case "text":
				if strings.TrimSpace(c.Text) != "" {
					prose = append(prose, c.Text)
				}
			case "tool_use":
				// The tool call is a content block, not its own event.
				a.tools++
				a.emit(agent.Event{
					Kind:   agent.KindToolStart,
					Tool:   c.Name,
					ID:     c.ID,
					Detail: a.detail(c.Name, c.Input),
					Tokens: a.tokens,
				})
				a.todo(c.Name, c.ID, c.Input)
				if c.Name == "Edit" || c.Name == "Write" {
					if a.edits == nil {
						a.edits = map[string]edit{}
					}
					a.edits[c.ID] = edit{tool: c.Name, input: c.Input}
				}
			}
		}
		if len(prose) > 0 {
			a.said = true
			a.partial = ""
			a.text = strings.TrimSpace(strings.Join(prose, " "))
			a.emit(agent.Event{Kind: agent.KindAssistantText, Text: a.text, Tokens: a.tokens})
		}

	case "user":
		// Tool results come back here. Only a failed or denied one is shown,
		// as a mark on its call; the rest stay off the screen.
		if e.Message == nil {
			return
		}
		var res toolUseResult
		_ = json.Unmarshal(e.ToolUseResult, &res)
		parent := ""
		if e.Parent != nil {
			parent = *e.Parent
		}
		for _, c := range e.Message.Content {
			if c.Type != "tool_result" {
				continue
			}
			out := resultText(c.Result)
			if c.IsError {
				a.emit(agent.Event{Kind: agent.KindToolFailed, ID: c.ToolUseID, Parent: parent, Text: firstLine(out)})
			}
			if t := res.Task; parent == "" && a.creates[c.ToolUseID] && t != nil {
				delete(a.creates, c.ToolUseID)
				a.subject(t.ID, t.Subject)
				a.emit(agent.Event{Kind: agent.KindTodo, ID: t.ID, Text: t.Subject, State: agent.TodoPending})
			}
			done := agent.Event{Kind: agent.KindToolDone, ID: c.ToolUseID, Parent: parent, Output: out, Tokens: a.tokens}
			if ed, ok := a.edits[c.ToolUseID]; ok {
				delete(a.edits, c.ToolUseID)
				if !c.IsError {
					done.File, done.Hunks = ed.change(res)
				}
			}
			a.emit(done)
		}

	case "result":
		if t := e.Usage.total(); t > a.tokens {
			a.tokens = t
		}
		a.ended = true
		a.isError = e.IsError
		a.cost = e.Cost
		a.models = e.ModelUsage
		// The authoritative final answer. Preferred over the last assistant
		// message because that is what the CLI itself considers the reply.
		if strings.TrimSpace(e.Result) != "" {
			a.text = strings.TrimSpace(e.Result)
			// Built-in commands such as /context answer only here, with no
			// assistant message; without this the turn looks silent.
			if !a.said {
				a.emit(agent.Event{Kind: agent.KindAssistantText, Text: a.text, Tokens: a.tokens})
			}
		}
		a.emit(agent.Event{Kind: agent.KindTurnEnd, Tokens: a.tokens})
	}
	// Other "system" records are hooks and progress — machinery, not work.
}

type toolUseResult struct {
	Task *struct {
		ID      string `json:"id"`
		Subject string `json:"subject"`
	} `json:"task"`
	FilePath string `json:"filePath"`
	Patch    []struct {
		OldStart int      `json:"oldStart"`
		OldLines int      `json:"oldLines"`
		NewStart int      `json:"newStart"`
		NewLines int      `json:"newLines"`
		Lines    []string `json:"lines"`
	} `json:"structuredPatch"`
}

type edit struct {
	tool  string
	input json.RawMessage
}

// change is the file an Edit or Write changed and how. The result's patch
// has line numbers; without one, the input gives the lines but no numbers,
// and a Write shows as all added.
func (ed edit) change(res toolUseResult) (string, []agent.Hunk) {
	var in struct {
		Path    string `json:"file_path"`
		Old     string `json:"old_string"`
		New     string `json:"new_string"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(ed.input, &in)
	file := cmp.Or(res.FilePath, in.Path)
	if len(res.Patch) > 0 {
		hunks := make([]agent.Hunk, len(res.Patch))
		for i, p := range res.Patch {
			hunks[i] = agent.Hunk{OldStart: p.OldStart, OldLines: p.OldLines, NewStart: p.NewStart, NewLines: p.NewLines, Lines: p.Lines}
		}
		return file, hunks
	}
	if ed.tool == "Write" {
		lines := prefixed("+", in.Content)
		return file, []agent.Hunk{{NewStart: 1, NewLines: len(lines), Lines: lines}}
	}
	old, new := prefixed("-", in.Old), prefixed("+", in.New)
	return file, []agent.Hunk{{OldLines: len(old), NewLines: len(new), Lines: append(old, new...)}}
}

// prefixed splits text into lines, each with the mark in front.
func prefixed(mark, text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		lines[i] = mark + lines[i]
	}
	return lines
}

// todoStates are Claude's task states in the server's terms.
var todoStates = map[string]string{
	"pending":     agent.TodoPending,
	"in_progress": agent.TodoActive,
	"completed":   agent.TodoDone,
	"deleted":     agent.TodoRemoved,
}

// todo follows Claude's task tools. A new task gets its id only in the
// result, so TaskCreate waits for it; TaskUpdate names the task itself.
func (a *accumulator) todo(tool, id string, input json.RawMessage) {
	switch tool {
	case "TaskCreate":
		if a.creates == nil {
			a.creates = map[string]bool{}
		}
		a.creates[id] = true
	case "TaskUpdate":
		var in struct {
			TaskID  string `json:"taskId"`
			Status  string `json:"status"`
			Subject string `json:"subject"`
		}
		if json.Unmarshal(input, &in) == nil && in.TaskID != "" {
			a.emit(agent.Event{Kind: agent.KindTodo, ID: in.TaskID, Text: in.Subject, State: todoStates[in.Status]})
		}
	}
}

// child takes a message of a subagent: its tool calls and its text are its
// own, and its usage is not the session's context.
func (a *accumulator) child(parent string, content []content) {
	for _, c := range content {
		switch c.Type {
		case "text":
			if t := strings.TrimSpace(c.Text); t != "" {
				a.emit(agent.Event{Kind: agent.KindAssistantText, Parent: parent, Text: t, Tokens: a.tokens})
			}
		case "tool_use":
			if c.Name == "SubagentHandback" {
				// The subagent's report to its session: its last words,
				// not a tool call.
				if r := firstString(c.Input); r != "" {
					a.emit(agent.Event{Kind: agent.KindAssistantText, Parent: parent, Text: r, Tokens: a.tokens})
					if a.book != nil && a.book.subagents[parent] != nil {
						a.book.subagents[parent].Summary = r
					}
				}
				continue
			}
			a.emit(agent.Event{Kind: agent.KindToolStart, Parent: parent, Tool: c.Name, ID: c.ID, Detail: detailOf(c.Input), Tokens: a.tokens})
			if c.Name == "Edit" || c.Name == "Write" {
				if a.edits == nil {
					a.edits = map[string]edit{}
				}
				a.edits[c.ID] = edit{tool: c.Name, input: c.Input}
			}
		}
	}
}

// book holds a session's subagents by the tool call that started them, and
// the same calls by Claude's task id.
type book struct {
	subagents map[string]*agent.Subagent
	tasks     map[string]string
}

// subagentStates are Claude's task states in the server's terms.
var subagentStates = map[string]string{
	"running":   agent.SubagentRunning,
	"completed": agent.SubagentDone,
	"failed":    agent.SubagentFailed,
	"killed":    agent.SubagentStopped,
	"stopped":   agent.SubagentStopped,
}

// subagent follows a subagent's task records. Only the first level shows:
// a subagent's own subagents are part of its work.
func (a *accumulator) subagent(e wire) {
	if a.book == nil {
		a.book = &book{}
	}
	bk := a.book
	id := e.ToolUseID
	if id == "" {
		id = bk.tasks[e.TaskID]
	}
	sub := bk.subagents[id]
	switch {
	case e.Subtype == "task_started" && e.SubagentType != "" && e.SpawnDepth <= 1 && id != "":
		if bk.subagents == nil {
			bk.subagents, bk.tasks = map[string]*agent.Subagent{}, map[string]string{}
		}
		sub = &agent.Subagent{Name: e.Description, Type: e.SubagentType, Prompt: e.Prompt,
			State: agent.SubagentRunning, Background: e.Backgrounded, Started: e.WrittenAt}
		bk.subagents[id], bk.tasks[e.TaskID] = sub, id
	case sub == nil:
		return
	case e.Subtype == "task_progress":
		sub.Doing = e.Description
	case e.Subtype == "task_updated" && e.Patch != nil:
		if st, ok := subagentStates[e.Patch.Status]; ok {
			sub.State = st
		}
		if e.Patch.EndTime > 0 {
			sub.Ended = time.UnixMilli(e.Patch.EndTime).UTC()
		}
	case e.Subtype == "task_notification":
		if st, ok := subagentStates[e.Status]; ok {
			sub.State = st
		} else if e.Status != "" {
			sub.State = agent.SubagentFailed
		}
		if e.SummaryIsReport {
			sub.Summary = strings.TrimSpace(e.Summary)
		}
		if sub.Ended.IsZero() {
			sub.Ended = e.WrittenAt
		}
	default:
		return
	}
	if e.Usage != nil && e.Usage.ToolUses > sub.Tools {
		sub.Tools = e.Usage.ToolUses
	}
	if sub.State != agent.SubagentRunning {
		sub.Doing = ""
	}
	snap := *sub
	// The notification is its last record.
	if e.Subtype == "task_notification" {
		delete(bk.subagents, id)
		delete(bk.tasks, e.TaskID)
	}
	a.emit(agent.Event{Kind: agent.KindSubagent, ID: id, Subagent: &snap, Tokens: a.tokens})
}

// firstString is the first string of a tool input object, as it is.
func firstString(raw json.RawMessage) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"report", "message", "text", "summary"} {
		var s string
		if json.Unmarshal(m[k], &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	for _, v := range m {
		var s string
		if json.Unmarshal(v, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// detail is what a tool row shows of the call's input.
func (a *accumulator) detail(tool string, input json.RawMessage) string {
	if tool != "TaskUpdate" {
		return detailOf(input)
	}
	var in struct {
		TaskID  string `json:"taskId"`
		Subject string `json:"subject"`
	}
	_ = json.Unmarshal(input, &in)
	a.subject(in.TaskID, in.Subject)
	return a.subjects[in.TaskID]
}

func (a *accumulator) subject(id, text string) {
	if id == "" || text == "" {
		return
	}
	if a.subjects == nil {
		a.subjects = map[string]string{}
	}
	a.subjects[id] = text
}

// resultText is a tool result's content: a string, or text blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func (a *accumulator) emit(e agent.Event) {
	if a.onEvent != nil {
		a.onEvent(e)
	}
}

// detailOf picks the interesting argument out of a tool input object, in the
// order the CLI emitted it: the first string is nearly always the path,
// command, or pattern worth showing.
func detailOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	tok, err := dec.Token()
	if err != nil {
		return ""
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return ""
	}
	for dec.More() {
		if _, err := dec.Token(); err != nil {
			return ""
		}
		var v any
		if err := dec.Decode(&v); err != nil {
			return ""
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.Join(strings.Fields(s), " ")
		}
	}
	return ""
}
