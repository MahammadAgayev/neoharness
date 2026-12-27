// Package model holds the plain types shared by the server, its HTTP API, and
// the TUI: what a workspace, a session, and a transcript event look like on the
// wire.
//
// It is a leaf with no behaviour beyond parsing and formatting. The TUI depends
// on it instead of on the server or the storage package, so the UI cannot reach
// past the API into state it does not own.
package model

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// State is where a session is, as the user sees it.
type State string

const (
	StateIdle     State = "idle"
	StateRunning  State = "running"
	StateWaiting  State = "waiting"
	StateResolved State = "resolved"
	// StateFailed is a session whose last turn failed, until the person
	// dismisses it or the session runs again.
	StateFailed State = "failed"
	// StateBackground is a session whose turn ended while its agent still
	// runs work in the background, such as a shell or a subagent.
	StateBackground State = "background"
)

// Role separates the one coordinator per workspace from its sessions. The
// coordinator gets the tools that open and resolve sessions; nothing else does.
type Role string

const (
	RoleCoordinator Role = "coordinator"
	RoleSession     Role = "session"
)

// Coordinator is the coordinator's name and MCP address in every workspace.
const Coordinator = "coordinator"

// User is the sender name for messages typed in the TUI.
const User = "user"

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidName checks a workspace or session name. Names are file names, MCP
// addresses, and buffer names at once, so they are kept to a slug.
func ValidName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("name %q must be lowercase letters, digits and dashes, at most 40 characters", name)
	}
	return nil
}

// Location is where a session runs.
type Location struct {
	// Host is the ssh host an older neoharness ran the session on. Such a
	// session keeps its transcript and runs no more.
	Host string `json:"host,omitempty"`
	Dir  string `json:"dir"`
}

func (l Location) String() string {
	if l.Host != "" {
		return l.Host + ":" + l.Dir
	}
	return l.Dir
}

// EventKind classifies a transcript entry.
type EventKind string

const (
	// EventMessage is input to a session: from the user, the coordinator, or a
	// peer. From says who.
	EventMessage EventKind = "message"
	// EventText is prose the agent wrote.
	EventText EventKind = "text"
	// EventTool is one tool call the agent made.
	EventTool EventKind = "tool"
	// EventTurnEnd closes a turn; Tools and Tokens describe it.
	EventTurnEnd EventKind = "turn"
	// EventError is a failed turn or a lost one.
	EventError EventKind = "error"
	// EventPermission is a pending permission request; ID identifies it.
	EventPermission EventKind = "permission"
	// EventAnswer is the user's answer to a permission request.
	EventAnswer EventKind = "answer"
	// EventAsk is a question the agent asked the person, in an old
	// transcript: the ask tool is gone. Options are its choices.
	EventAsk EventKind = "ask"
	// EventProgress is a progress report.
	EventProgress EventKind = "progress"
	// EventNote is something the server did to the session: opened, resolved.
	EventNote EventKind = "note"
	// EventClear starts the conversation again: what came before it is no
	// longer on screen or in Claude's context.
	EventClear EventKind = "clear"
	// EventShell is a command the user ran with `!`: Detail is the command.
	// It comes twice with the same ID, when it starts and when it ends; the
	// second has the output in Text and the exit code.
	EventShell EventKind = "shell"
	// EventArtifact is a document the session wrote: Detail is its name, Text
	// its title.
	EventArtifact EventKind = "artifact"
	// EventNotice is what a coordinator told the person with notify, in an old transcript;
	// NeedsYou says the person must act.
	EventNotice EventKind = "notice"
	// EventTakeBack takes the person's last message, Text, off the screen:
	// they took it back to the prompt.
	EventTakeBack EventKind = "takeback"
	// EventToolDone is a tool call's result, by the call's ID: Added and
	// Removed count the lines it changed, Rows the lines of its output. The
	// result itself is read apart, so the transcript stays small.
	EventToolDone EventKind = "tool done"
	// EventSubagent is how a subagent the session started stands now, by the
	// ID of the tool call that started it. The latest one replaces the ones
	// before it.
	EventSubagent EventKind = "subagent"
)

// The states of a subagent.
const (
	SubagentRunning = "running"
	SubagentDone    = "done"
	SubagentFailed  = "failed"
	SubagentStopped = "stopped"
)

// Subagent is a subagent's state, for EventSubagent.
type Subagent struct {
	// Name says what it was started for, Type what kind of subagent it
	// is, and Prompt is the brief it was given.
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// Doing is what it does now, while it runs.
	Doing string `json:"doing,omitempty"`
	State string `json:"state"`
	// Summary is its report, once it is done.
	Summary    string    `json:"summary,omitempty"`
	Tools      int       `json:"tools,omitempty"`
	Background bool      `json:"background,omitempty"`
	Started    time.Time `json:"started,omitzero"`
	Ended      time.Time `json:"ended,omitzero"`
}

// Event is one transcript entry.
type Event struct {
	At time.Time `json:"at"`
	// Offset is the position after this entry in the transcript log.
	Offset int64     `json:"offset,omitempty"`
	Kind   EventKind `json:"kind"`
	From   string    `json:"from,omitempty"`
	Text   string    `json:"text,omitempty"`
	Tool   string    `json:"tool,omitempty"`
	Detail string    `json:"detail,omitempty"`
	ID     string    `json:"id,omitempty"`
	// Parent is the tool call that started the subagent this event is of;
	// empty for the session's own events.
	Parent string `json:"parent,omitempty"`
	Tools  int    `json:"tools,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Exit   int    `json:"exit,omitempty"`
	// Background is how many background tasks a turn end left running.
	Background int `json:"background,omitempty"`
	// Version is an artifact's version.
	Version  int  `json:"version,omitempty"`
	NeedsYou bool `json:"needsYou,omitempty"`
	// Options are the choices of a question.
	Options []string `json:"options,omitempty"`
	// Added, Removed and Rows describe a tool's result, for EventToolDone.
	Added   int `json:"added,omitempty"`
	Removed int `json:"removed,omitempty"`
	Rows    int `json:"rows,omitempty"`
	// Subagent is the state, for EventSubagent.
	Subagent *Subagent `json:"subagent,omitempty"`
}

// ToolResult is what one tool call returned. It is kept apart from the
// transcript, which holds only the call.
type ToolResult struct {
	ID     string `json:"id"`
	Output string `json:"output,omitempty"`
	// Cut is how many bytes were cut from the middle of Output.
	Cut int `json:"cut,omitempty"`
	// File is the file the call changed, and Hunks the change.
	File  string `json:"file,omitempty"`
	Hunks []Hunk `json:"hunks,omitempty"`
}

// Hunk is one changed part of a file, as in a unified diff. Lines start
// with ' ', '-' or '+'. A start of 0 means the line number is not known.
type Hunk struct {
	OldStart int      `json:"oldStart,omitempty"`
	OldLines int      `json:"oldLines,omitempty"`
	NewStart int      `json:"newStart,omitempty"`
	NewLines int      `json:"newLines,omitempty"`
	Lines    []string `json:"lines"`
}

// WaitKind says what a wait is and how it is resolved.
type WaitKind string

const (
	// WaitPermission is answered with allow or deny.
	WaitPermission WaitKind = "permission"
	// WaitFailed is a turn that failed; it goes when the session runs again
	// or the person dismisses it.
	WaitFailed WaitKind = "failed"
)

// Wait is one item of the waits list: something that needs the person, in
// any workspace. ID names it to Answer or Dismiss. The list is oldest first.
type Wait struct {
	Workspace string    `json:"workspace"`
	Session   string    `json:"session"`
	Kind      WaitKind  `json:"kind"`
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Since     time.Time `json:"since"`
}

// JournalEntry is one fact of a workspace's journal: what happened to a
// session that matters outside its chat. Kind says what; ID names the
// permission or question it is about; Tools counts a turn's tool
// calls. Seq
// rises across the server. Workspace is set when it leaves the server.
type JournalEntry struct {
	Seq       int64     `json:"seq"`
	At        time.Time `json:"at"`
	Workspace string    `json:"workspace,omitempty"`
	Session   string    `json:"session"`
	Kind      string    `json:"kind"`
	ID        string    `json:"id,omitempty"`
	Text      string    `json:"text,omitempty"`
	Tools     int       `json:"tools,omitempty"`
	// Options are the choices of a question.
	Options []string `json:"options,omitempty"`
}

// The kinds of journal entry.
const (
	JournalOpened     = "opened"
	JournalStarted    = "started" // a turn starts
	JournalTurn       = "turn"    // a turn ended well: Text is its reply, Tools its tool calls
	JournalFailed     = "failed"
	JournalRecap      = "recap"
	JournalDone       = "done" // a todo item
	JournalArtifact   = "artifact"
	JournalAsked      = "asked"
	JournalPaused     = "paused"  // the queue waits for the person: Text says why
	JournalResumed    = "resumed" // the queue goes on, or is empty
	JournalPermission = "permission"
	JournalDecided    = "decided"   // a permission's answer
	JournalWrote      = "wrote"     // the person wrote to the session
	JournalDismissed  = "dismissed" // the person skipped a question, or dismissed a failure
	JournalResolved   = "resolved"
	JournalReopened   = "reopened"
)

// Artifact is a markdown document an agent wrote for the person to read. Its
// text is stored apart from this summary.
type Artifact struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Session string `json:"session"`
	Version int    `json:"version"`
	// UserEdit says the newest version is the person's edit.
	UserEdit  bool      `json:"userEdit,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Merge is what an edit of an artifact becomes when it is merged into the
// newest version, Version. Merged has every change that merged; where both
// sides changed the same lines it keeps the edit's side, and Conflicts says
// where. Clean says there are none.
type Merge struct {
	Merged    string     `json:"merged"`
	Clean     bool       `json:"clean"`
	Version   int        `json:"version"`
	Conflicts []Conflict `json:"conflicts,omitempty"`
}

// Conflict is where both sides changed the same block, as lines: [first,
// end) from 0, in the base, the edit (Ours), the newest version (Theirs) and
// the merged text. A range always holds whole blocks.
type Conflict struct {
	Base   [2]int `json:"base"`
	Ours   [2]int `json:"ours"`
	Theirs [2]int `json:"theirs"`
	Merged [2]int `json:"merged"`
}

// Permission is a request waiting for the user.
type Permission struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`
	Detail string `json:"detail"`
	// Scope is what "allow always" covers; empty when it is not offered.
	Scope string `json:"scope,omitempty"`
	// From is the subagent that asks; empty when the session itself does.
	From string `json:"from,omitempty"`
}

// RecapAway is how long the person must be away before the recap shows
// when they come back. A shorter break leaves the work fresh in mind.
const RecapAway = 2 * time.Minute

// SessionView is a session as the API shows it.
type SessionView struct {
	Plugins   PluginState `json:"plugins,omitempty"`
	Workspace string      `json:"workspace"`
	Name      string      `json:"name"`
	Role      Role        `json:"role"`
	Location  Location    `json:"location"`
	State     State       `json:"state"`
	Queued    int         `json:"queued"`
	Empty     bool        `json:"empty,omitempty"` // the transcript has no entries
	// Background is how many tasks the agent runs in the background.
	Background int `json:"background,omitempty"`
	// Subagents are the subagents that run now, in the background or not, by
	// the ID of the tool call that started them. A subagent of the
	// transcript that is not here does not run, whatever its last event
	// said: it ended with its process.
	Subagents []string `json:"runningSubagents,omitempty"`
	// WakeAt is when the session asked to be woken; zero is never.
	WakeAt     time.Time   `json:"wakeAt,omitzero"`
	Waiting    string      `json:"waiting,omitempty"`
	Permission *Permission `json:"permission,omitempty"`
	// Can is what can be done to the session now, by the rules the server
	// acts on, so a client offers only what works.
	Can     []string `json:"can,omitempty"`
	Pending []Event  `json:"pending,omitempty"` // queued, not yet in the transcript
	// Reply is the start of the last turn's reply; empty while a turn runs,
	// as it is older news then.
	Reply string `json:"reply,omitempty"`
	// Recap is where the session's work stands, in its own words, and
	// RecapAt when it wrote it. It shows above the prompt when the person
	// comes back after RecapAway.
	Recap   string    `json:"recap,omitempty"`
	RecapAt time.Time `json:"recapAt,omitzero"`
	// Todos is the todo list the session keeps while it works, in the
	// order it made the items.
	Todos    []Todo    `json:"todos,omitempty"`
	Progress *Progress `json:"progress,omitempty"`
	// Model, Context and ContextWindow are as of the last turn. Branch is
	// the git branch of the session's folder, empty outside a repository.
	Model         string    `json:"model,omitempty"`
	Context       int       `json:"context,omitempty"`
	ContextWindow int       `json:"contextWindow,omitempty"`
	Branch        string    `json:"branch,omitempty"`
	Since         time.Time `json:"since"`
	UpdatedAt     time.Time `json:"updatedAt"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Progress is the model's estimate of the current task, separate from todos.
type Progress struct {
	Percent int       `json:"percent"`
	Left    string    `json:"left"`
	At      time.Time `json:"at"`
	Stale   bool      `json:"stale,omitempty"`
}

// Todo is one item of a session's todo list.
type Todo struct {
	ID    string    `json:"id"`
	Text  string    `json:"text"`
	State TodoState `json:"state"`
}

// TodoState is where a todo item stands.
type TodoState string

const (
	TodoPending TodoState = "pending"
	TodoActive  TodoState = "active"
	TodoDone    TodoState = "done"
)

// TerminalCommand opens the agent's own UI for a command it handles there.
type TerminalCommand struct {
	Dir  string   `json:"dir"`
	Args []string `json:"args"`
}

// Completions is what the prompt of a session can complete: `/` commands,
// and after `@` the sessions of its workspace and the files in its folder.
type Completions struct {
	Commands []string `json:"commands"`
	// CommandHelp is a line about some of the commands, by name.
	CommandHelp map[string]string `json:"commandHelp,omitempty"`
	Files       []string          `json:"files"`
	Sessions    []string          `json:"sessions"`
	// Many says the folder has too many files to send: Files are only those
	// whose path holds Query, and the prompt asks again as its word changes.
	Many  bool   `json:"many,omitempty"`
	Query string `json:"query,omitempty"`
}

// TurnCost is one paid turn or progress estimate. Failed calls count too.
type TurnCost struct {
	At        time.Time `json:"at"`
	Workspace string    `json:"workspace,omitempty"`
	Session   string    `json:"session"`
	Model     string    `json:"model,omitempty"`
	Cost      float64   `json:"cost"`
	Tools     int       `json:"tools,omitempty"`
	Progress  bool      `json:"progress,omitempty"`
	Plugin    string    `json:"plugin,omitempty"`
}

// CostReport is what a workspace, or every workspace, cost. Total and Sessions
// count every turn ever; Days, Models and Top only the turns in the cost
// logs, which began later: Since is the first of them.
type CostReport struct {
	Total        float64            `json:"total"`
	Today        float64            `json:"today"`
	ProgressCost float64            `json:"progressCost,omitempty"`
	PluginCosts  map[string]float64 `json:"pluginCosts,omitempty"`
	Since        time.Time          `json:"since"`
	Sessions     []CostPart         `json:"sessions"`
	// Workspaces is filled only for every workspace.
	Workspaces []CostPart `json:"workspaces"`
	Models     []CostPart `json:"models"`
	// Days are the last 14, oldest first, each as YYYY-MM-DD in local time.
	Days []CostPart `json:"days"`
	// Top are the turns that cost the most, the most first.
	Top []TurnCost `json:"top"`
}

// CostPart is the cost of one session, workspace, model or day.
type CostPart struct {
	Workspace string  `json:"workspace,omitempty"`
	Name      string  `json:"name"`
	Cost      float64 `json:"cost"`
	Turns     int     `json:"turns,omitempty"`
}

// Choices are what /model and /effort of a session take, and what it has now.
// Empty Model or Effort is the agent's default.
type Choices struct {
	Model   string        `json:"model"`
	Effort  string        `json:"effort"`
	Models  []ModelChoice `json:"models"`
	Efforts []string      `json:"efforts"`
}

// ModelChoice is one model of /model. Version is the model it runs now.
type ModelChoice struct {
	Name        string   `json:"name"`
	Label       string   `json:"label,omitempty"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	Efforts     []string `json:"efforts,omitempty"`
}

// WorkspaceView is a workspace with a summary of its sessions.
type WorkspaceView struct {
	Name      string        `json:"name"`
	Pin       string        `json:"pin,omitempty"`
	CreatedAt time.Time     `json:"createdAt"`
	Counts    map[State]int `json:"counts"`
	// Coordinator is the coordinator's state; Counts are the sessions'.
	Coordinator State `json:"coordinator,omitempty"`
	// Live counts the turns a server restart would cut, also one that waits
	// for a permission.
	Live int `json:"live,omitempty"`
	// LastUsed is when a session of the workspace last changed.
	LastUsed time.Time `json:"lastUsed,omitzero"`
	// Activity is turns per hour over the last 24 hours, oldest first.
	Activity []int `json:"activity"`
	// CoordinatorAgent and SessionsAgent are the agents the roles run here,
	// and AgentNames every agent of the config, for :setlocal.
	CoordinatorAgent string   `json:"coordinatorAgent,omitempty"`
	SessionsAgent    string   `json:"sessionsAgent,omitempty"`
	AgentNames       []string `json:"agentNames,omitempty"`
	// ReopenCompact is what a resolved session with a full context does when
	// the coordinator reopens it: compact, ask or off.
	ReopenCompact string `json:"reopenCompact,omitempty"`
	// AutoCompact is the context percent at which a session compacts
	// before its next turn; 0 never.
	AutoCompact int `json:"autoCompact"`
	// TextWidth is the widest column of reading text, chats and artifacts;
	// 0 is the full width.
	TextWidth int `json:"textWidth"`
}

// UpdateKind classifies a server update.
type UpdateKind string

const (
	UpdateEvent     UpdateKind = "event"
	UpdateSession   UpdateKind = "session"
	UpdateWorkspace UpdateKind = "workspace"
	// UpdateDeleted says Session no longer exists, or with no Session, that
	// the whole workspace is gone.
	UpdateDeleted UpdateKind = "deleted"
	// UpdateArtifact says an artifact was written.
	UpdateArtifact UpdateKind = "artifact"
	// UpdateStopped is the last update of a server that was asked to stop. A
	// client must not start a new server for it.
	UpdateStopped UpdateKind = "stopped"
	// UpdateWaits is the whole waits list, after it changed.
	UpdateWaits UpdateKind = "waits"
	// UpdateDelta is the reply a session writes now: Text is the text so far.
	// It is never in the transcript; the text event that follows replaces
	// it, and an empty Text drops it.
	UpdateDelta UpdateKind = "delta"
)

// Update is one change pushed to subscribers.
type Update struct {
	PluginEvent *PluginEvent   `json:"pluginEvent,omitempty"`
	Kind        UpdateKind     `json:"kind"`
	Workspace   string         `json:"workspace"`
	Session     string         `json:"session,omitempty"`
	Event       *Event         `json:"event,omitempty"`
	View        *SessionView   `json:"view,omitempty"`
	Summary     *WorkspaceView `json:"summary,omitempty"`
	Artifact    *Artifact      `json:"artifact,omitempty"`
	Waits       []Wait         `json:"waits,omitempty"`
	Text        string         `json:"text,omitempty"`
}

// Decision is the user's answer to a permission request.
type Decision string

const (
	Allow  Decision = "allow"
	Always Decision = "always"
	Deny   Decision = "deny"
)

// What can be done to a session now, in SessionView.Can.
const (
	CanStop     = "stop"     // a turn runs
	CanTakeBack = "takeback" // a message of the person's runs and can come back
	CanAnswer   = "answer"   // a permission waits
	CanAlways   = "always"   // the permission can be allowed always
)

// Allows says whether can is in v.Can.
func (v SessionView) Allows(can string) bool {
	for _, c := range v.Can {
		if c == can {
			return true
		}
	}
	return false
}

// ErrNotFound is the error of a workspace, session or artifact that is not
// there. The local API answers it with 404, and the client gives it back.
var ErrNotFound = errors.New("not found")

// NotFound is an error that says msg and is ErrNotFound.
func NotFound(msg string) error { return notFound(msg) }

type notFound string

func (e notFound) Error() string        { return string(e) }
func (e notFound) Is(target error) bool { return target == ErrNotFound }
