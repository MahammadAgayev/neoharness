// Package agent is the boundary between the server and whichever coding CLI
// actually does the work.
//
// The server must be testable without spawning a model, and adding a second CLI
// must not touch the server at all. Both fall out of one rule: nothing in this
// package knows what a "claude" is. Adapters live in subpackages and are
// handed to the server as an Agent.
//
// The Event set is deliberately the intersection of what the supported CLIs can
// report, not the union. A field that only one of them can fill would grow a
// "does this agent support X" question at every call site, and the answer would
// be load-bearing for the display. Anything an adapter cannot express it simply
// never emits.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ErrProgressUnavailable means the provider has no isolated side question.
var ErrProgressUnavailable = errors.New("this agent does not support progress estimates")

// ProgressEstimator asks about the current conversation without adding a turn.
type ProgressEstimator interface {
	EstimateProgress(ctx context.Context, req ProgressRequest) (ProgressEstimate, error)
}

type ProgressRequest struct {
	Conversation string
	Dir          string
	SystemPrompt string
}

type ProgressEstimate struct {
	Percent *int
	Left    string
	Cost    float64
}

// ConversationAsker reads a conversation in a separate, tool-free request.
type ConversationAsker interface {
	Ask(context.Context, AskRequest) (AskResult, error)
}

type AskRequest struct {
	Conversation, Dir, SystemPrompt, Model, Effort, Prompt string
	Schema                                                 json.RawMessage
}

type AskResult struct {
	JSON json.RawMessage
	Cost float64
}

// Kind classifies an event from an adapter.
type Kind int

const (
	// KindToolStart is one tool invocation beginning. The bulk of the stream.
	KindToolStart Kind = iota
	// KindAssistantText is prose the model emitted: a completed message. It
	// replaces the KindTextDelta events that led to it.
	KindAssistantText
	// KindTurnEnd is one model turn finished (a response plus its tool calls).
	KindTurnEnd
	// KindError is the agent reporting a failure inside an otherwise live stream.
	// A process that dies is a Result error instead.
	KindError
	// KindToolFailed is a tool call that failed or was denied: ID is the
	// KindToolStart's, Text the first line of why.
	KindToolFailed
	// KindTodo changes one item of the session's todo list: ID names it,
	// Text is its new text and State its new state. Empty ones are unchanged.
	KindTodo
	// KindTextDelta is the reply as it is written: Text is the text so far
	// of the message the model writes now. An adapter that cannot stream
	// sends none.
	KindTextDelta
	// KindBackground says how much work the agent runs in the background
	// now, in Background: shells or subagents that go on after the turn.
	KindBackground
	// KindToolDone is a tool call's result: ID is the KindToolStart's,
	// Output what it returned. A call that changed a file names it in File,
	// with the change in Hunks.
	KindToolDone
	// KindSubagent is how a subagent the agent started stands now: ID is
	// the tool call that started it, Subagent the whole of its state, so
	// the latest event replaces the ones before it.
	KindSubagent
	KindPromptStarted
)

// The states of a subagent, for KindSubagent.
const (
	SubagentRunning = "running"
	SubagentDone    = "done"
	SubagentFailed  = "failed"
	SubagentStopped = "stopped"
)

// Subagent is a subagent's state. model.Subagent has the same fields, and the
// server converts one to the other, so the two cannot drift apart.
type Subagent struct {
	// Name says what it was started for, Type what kind of subagent it is,
	// and Prompt is the brief it was given.
	Name, Type, Prompt string
	// Doing is what it does now, while it runs.
	Doing string
	State string
	// Summary is its report, once it is done.
	Summary string
	// Tools is how many tool calls it made.
	Tools int
	// Background says the turn did not wait for it.
	Background     bool
	Started, Ended time.Time
}

// The states of a todo item, for KindTodo.
const (
	TodoPending = "pending"
	TodoActive  = "active"
	TodoDone    = "done"
	TodoRemoved = "removed"
)

func (k Kind) String() string {
	switch k {
	case KindToolStart:
		return "tool"
	case KindAssistantText:
		return "text"
	case KindTurnEnd:
		return "turn"
	case KindError:
		return "error"
	case KindToolFailed:
		return "tool failed"
	case KindTodo:
		return "todo"
	case KindTextDelta:
		return "text delta"
	case KindBackground:
		return "background"
	case KindToolDone:
		return "tool done"
	case KindSubagent:
		return "subagent"
	case KindPromptStarted:
		return "prompt started"
	}
	return "unknown"
}

// Event is one thing that happened during a turn, already normalised.
type Event struct {
	Kind Kind
	// Tool is the tool name, for KindToolStart.
	Tool string
	// ID ties a KindToolFailed to its KindToolStart.
	ID string
	// Parent is the tool call that started the subagent this event is of;
	// empty for the agent's own events.
	Parent string
	// Subagent is the state, for KindSubagent.
	Subagent *Subagent
	// Detail is the interesting argument to that tool — a path, a command, a
	// pattern — flattened to a single line. Which argument that is varies by
	// tool and by CLI, so picking it is the adapter's job, not the display's.
	Detail string
	// Text is prose, for KindAssistantText and KindError.
	Text string
	// State is a todo item's new state, for KindTodo.
	State string
	// Background is the number of background tasks, for KindBackground.
	Background int
	// Output, File and Hunks are a tool's result, for KindToolDone.
	Output string
	File   string
	Hunks  []Hunk
	// Tokens is cumulative total tokens as last reported. Providers report this
	// at unpredictable points and some only at the end, so it is monotonic
	// rather than incremental: see Result.Tokens.
	Tokens int
	Prompt *Prompt
}

// Prompt names the active conversation. The adapter cancels Context when work
// ends, before collecting the result.
type Prompt struct {
	Context             context.Context
	Conversation, Model string
}

// Hunk is one changed part of a file, as in a unified diff. Lines start
// with ' ', '-' or '+'. A start of 0 means the line number is not known.
// model.Hunk has the same fields, and the server converts one to the other.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	Lines              []string
}

// Request is one agent invocation: one turn of a session.
type Request struct {
	// Prompt is the user-role instruction for this turn.
	Prompt string
	// Images go with the prompt, in order; the prompt names them as
	// `[image 1]` and so on.
	Images []Image
	// SystemPrompt is added to the CLI's own system prompt: who this session
	// is in the workspace.
	SystemPrompt string
	// Cwd is the directory the agent operates on.
	Cwd string
	// Conversation is the id the CLI keeps its conversation under. With Resume
	// false the turn creates it; with Resume true the turn continues it, so a
	// session is one long conversation across turns and restarts.
	Conversation string
	Resume       bool
	// Harness is the neoharness MCP server for this session. The adapter adds
	// it to the CLI's servers and asks it before a tool call the CLI may not
	// make on its own, so a person can answer without a terminal.
	Harness Harness
	// HarnessOnly leaves the session only the harness tools: no files, no
	// shell, none of the person's own tools. A session that manages others
	// has no use for them, and their descriptions fill its context.
	HarnessOnly bool
	// Model and Effort choose the model and effort level; empty leaves the
	// CLI's default.
	Model  string
	Effort string
	// Follow sends no prompt. It waits on the background work the last turn
	// of the conversation left (Result.Background) and returns when the CLI
	// ends a turn of its own, which it starts when that work ends. With no
	// work, and no turn of its own soon, it returns an empty Result.
	// Cancelling ctx before the CLI starts that turn only stops the wait.
	Follow bool
	// Permit asks the person about a tool call, for a CLI that asks over its
	// own protocol rather than through the harness. It blocks until they
	// answer or ctx ends; msg says why on a deny.
	Permit func(ctx context.Context, p Permission) (allow bool, msg string)
	// OnEvent receives events as they arrive. Called from the adapter's read
	// goroutine, one at a time, never concurrently. May be nil.
	OnEvent func(Event)
}

// Image is a picture with its media type, such as image/png.
type Image struct {
	Type string
	Data []byte
}

// Harness is an MCP server over HTTP, reached with a bearer token.
type Harness struct {
	URL   string
	Token string
}

// Permission is a question an agent asks before a tool call, in terms the server
// can show and remember. The adapter fills it from its own tool schema.
type Permission struct {
	Tool string
	// Detail is the interesting argument, on one line.
	Detail string
	// Scope is what an "allow always" remembers and the person sees on the
	// card, such as `git push`. Empty means the call is never covered by a
	// rule and gets no "always".
	Scope string
	// Call is the tool call that asks, when the agent says, so a
	// subagent's call can be named.
	Call string
}

// PermissionPrompt is how a CLI that asks over the harness's MCP permission
// tool is understood: the adapter turns the tool call into a Permission, and
// the person's answer into the reply the CLI expects. The MCP server knows
// only this, not the CLI.
type PermissionPrompt interface {
	// Ask is the card for a call to tool with input, in the session's
	// folder dir; ok is false for a call that needs no card.
	Ask(tool string, input json.RawMessage, dir string) (p Permission, ok bool)
	// Reply is what the CLI reads back: allow, or deny with msg.
	Reply(allow bool, msg string, input json.RawMessage) string
}

// Efforter is an Agent that names the effort levels it takes. The server checks
// /effort against them; without it, or with no levels, any level goes to the
// agent.
type Efforter interface {
	Efforts() []string
}

// TerminalCommander offers commands that need the agent's own terminal UI.
type TerminalCommander interface {
	TerminalCommands() map[string]string
	OpenTerminalCommand(conversation, text string) []string
}

// Modeler is an Agent that names the models it takes, for a bare /model to
// show the choice. Any name still goes to the agent. Models can be slow: the
// agent may ask its CLI.
type Modeler interface {
	Models(ctx context.Context) []Model
}

// Model is one choice of /model.
type Model struct {
	// Name is what /model takes, as "opus".
	Name string
	// Label is the name to show, and Version the model it runs now.
	Label       string
	Version     string
	Description string
	// Efforts are the levels the model takes; empty when it says nothing.
	Efforts []string
}

// Result is what one invocation produced, and what it cost.
type Result struct {
	// Text is the agent's final prose.
	Text string
	// Tools is the number of tool calls made.
	Tools int
	// Tokens is the highest cumulative token count seen.
	Tokens int
	// ExitCode is the process exit status; non-zero means the invocation failed
	// and Text must not be trusted.
	ExitCode int
	// Stderr is captured standard error, for reporting a failure. Trimmed by the
	// adapter to something loggable.
	Stderr string
	// Commands is the slash commands the CLI offers in this session, without
	// the `/`. Empty when the CLI did not say.
	Commands []string
	// CommandHelp is a line about each command, by name, where the CLI gave one.
	CommandHelp map[string]string
	// Model is the model the session runs, as the CLI names it.
	Model string
	// Context is how many tokens the last model call carried, out of
	// ContextWindow: how full the conversation is.
	Context       int
	ContextWindow int
	// Cost is what this invocation cost in US dollars.
	Cost float64
	// Background is the number of background tasks still running when the
	// turn ended. The caller can Follow them.
	Background int
	// Lost says the agent has no record of the conversation the request
	// resumed. The caller starts a new conversation and sends the prompt again.
	Lost bool
	// Conversation is the id the CLI gave a conversation that this turn
	// created, for a CLI that makes its own ids. The caller resumes with it.
	// Empty means Request.Conversation stands.
	Conversation string
}

// Agent runs one turn and reports what happened.
//
// Implementations must be safe to call sequentially with the same value.
type Agent interface {
	// Run executes one turn. It returns an error only when the invocation could
	// not be carried out at all (the binary is missing, the context was
	// cancelled). A model that ran and failed is a Result with a non-zero
	// ExitCode, not an error.
	//
	// Cancelling ctx interrupts the turn: the agent asks its CLI to stop the
	// turn and keep the conversation, and returns once it has stopped. The
	// next Run with Resume continues the same conversation. An agent that
	// cannot interrupt ends its process.
	Run(ctx context.Context, req Request) (Result, error)
}

// Settings are what one agent of the config runs.
type Settings struct {
	// Command runs the agent; it may be a wrapper.
	Command []string
	// Permissions is "allow" to run without asking. Empty asks, as the kind
	// decides.
	Permissions string
}

// Provider makes the agents of one kind, such as claude. It lives as long as
// the server, so it can keep things between turns that an Agent, made again for
// each turn, cannot: a running process, for example. All agents of the kind
// share it, so a session that changes agent finds what the old one kept.
type Provider interface {
	// Agent returns the agent with settings s.
	Agent(s Settings) Agent
	// Close ends what the provider keeps. The server calls it after its turns
	// ended.
	Close()
}
