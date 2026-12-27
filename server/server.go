// Package server owns every workspace and session while neoharness runs: it queues
// messages, runs one turn at a time per session, routes messages between
// sessions, holds permission requests until the user answers, and pushes every
// change to subscribers.
//
// The server is the only writer of workspace state. It knows agents only through
// agent.Agent and a factory, and knows nothing of MCP, HTTP, or the TUI;
// those are thin adapters around the methods here. That is what lets its tests
// drive it with a scripted fake in milliseconds.
package server

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// Defaults.
const (
	// MaxAgentTurns stops two sessions from messaging each other forever. After
	// this many turns in a row that the user did not start, a session waits
	// for the user.
	MaxAgentTurns = 20
	// TurnTimeout catches a wedged turn, not a slow one.
	TurnTimeout = 4 * time.Hour
	// filesTTL is how long a folder's file list is reused: the prompt asks on
	// every Insert.
	filesTTL = 30 * time.Second
	// MaxReadTail is the most events read_session returns at once.
	MaxReadTail = 200
)

// AgentFactory builds the agent that runs a session's turns. name is the
// agent the session's role runs in its workspace.
type AgentFactory func(name string, p workspace.Workspace, t workspace.Session) agent.Agent

// FileLister lists the files in a location, relative to its folder: all of
// them, or with a query only those whose path holds it. many says there are
// too many to list, and the folder must be searched.
type FileLister func(ctx context.Context, l model.Location, query string) (paths []string, many bool, err error)

// BranchReader reads the git branch of a location; empty outside a
// repository.
type BranchReader func(ctx context.Context, l model.Location) (string, error)

// ShellRunner runs a command line in a location's folder, in the user's
// shell, and returns stdout and stderr together with the exit code.
type ShellRunner func(ctx context.Context, l model.Location, command string) (out string, exit int, err error)

// Defaults are an agent's settings for a session that chose none of its own.
type Defaults struct {
	// Model and Effort are for a session with no /model or /effort of its
	// own. Empty leaves the agent's default.
	Model, Effort string
	// ContextWindow, when not 0, is the most of a model's window that
	// counts: the context percentage is of this, so it warns in time to
	// /compact.
	ContextWindow int
}

// Config is how the server is wired.
type Config struct {
	Factory AgentFactory
	// MCPPort is where the MCP server listens, on 127.0.0.1.
	MCPPort int
	// Agents are the agents of the config, by name. Coordinator names the
	// coordinator's agent, and Sessions the sessions'; empty is the
	// coordinator's. A workspace can choose others with SetLocal.
	Agents                map[string]Defaults
	Coordinator, Sessions string
	MaxAgentTurns         int
	TurnTimeout           time.Duration
	// DeferStart lets the caller install plugins before running saved work.
	DeferStart bool
	// Files lists a session's folder for `@` completion. Nil lists nothing.
	Files FileLister
	// Branch reads a session's git branch for the status line. Nil reads
	// nothing.
	Branch BranchReader
	// Shell runs `!` commands. Nil refuses them.
	Shell ShellRunner
	// ReopenCompact is what happens when the coordinator writes to a resolved
	// session whose context is past CompactWarn percent: one of the Reopen
	// constants; empty is ReopenAsk. A workspace can choose another with
	// SetLocal. CompactWarn 0 never compacts.
	ReopenCompact string
	CompactWarn   int
	// AutoCompact is the context percent at which a session compacts before
	// its next turn; 0 never. A workspace can choose another with SetLocal.
	AutoCompact int
	// TextWidth is the widest column of reading text in the clients; 0 is
	// the full width. A workspace can choose another with SetLocal.
	TextWidth int
}

// What a reopened session with a full context does before the coordinator's
// message: compact first, ask the person, or nothing.
const (
	ReopenCompact = model.ReopenCompact
	ReopenAsk     = model.ReopenAsk
	ReopenOff     = model.ReopenOff
)

// Server is the running state of every workspace.
type Server struct {
	pluginPrompts map[model.Role][]string
	pluginUI      model.PluginUI
	cfg           Config

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu         sync.Mutex
	workspaces map[string]*space
	tokens     map[string]ident
	subs       map[int]chan model.Update
	nextSub    int
	nextPerm   int
	// journalSeq is the last Seq a journal entry got, in any workspace.
	journalSeq int64
	// lastWaits is the waits list as last published.
	lastWaits []model.Wait

	filesMu sync.Mutex
	files   map[model.Location]fileList
}

type fileList struct {
	at    time.Time
	paths []string
	many  bool
}

type space struct {
	p        workspace.Workspace
	sessions map[string]*session
	// journal is the workspace's journal, oldest first.
	journal []model.JournalEntry
}

type session struct {
	askCancel          context.CancelFunc
	pluginConversation string
	t                  *workspace.Session
	started            bool // the current turn produced output, so its session exists
	run                *turnRun
	background         int
	// subagents are the subagents that run now, by the tool call that
	// started them.
	subagents map[string]bool
	// subNames are the subagents' names, and subCalls the subagent of each
	// of their tool calls, so a permission names who asks.
	subNames map[string]string
	subCalls map[string]string
	// interrupted marks a turn that SendNow or Stop stopped; dropped says
	// Stop did, so the messages of the turn do not go again.
	interrupted, dropped bool
	// wake is the timer of the session's wake-up.
	wake  *time.Timer
	perms []*pending
	state model.State
	// deleted stops a turn that is still unwinding from writing the session
	// back to disk.
	deleted   bool
	branch    string
	hasEvents bool
	// autoTried stops a summary that fails from being asked for again
	// before every turn of the same session.
	autoTried   bool
	pluginBoard map[string]string
	widgets     []model.Widget
	// f is what the journal says of the session now.
	f facts
	// stream is the reply so far, which streamTimer sends; streamed says
	// clients show some of it.
	stream      string
	streamTimer *time.Timer
	streamed    bool
}

type pending struct {
	model.Permission
	done chan model.Decision
	msg  string
	at   time.Time
}

type ident struct {
	workspace string
	session   string
}

// Identity is who an MCP token belongs to.
type Identity struct {
	Workspace string
	Session   string
	Role      model.Role
}

// New loads every workspace from disk and resumes any queued work.
func New(cfg Config) (*Server, error) {
	if cfg.MaxAgentTurns == 0 {
		cfg.MaxAgentTurns = MaxAgentTurns
	}
	if cfg.TurnTimeout == 0 {
		cfg.TurnTimeout = TurnTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &Server{
		cfg:        cfg,
		ctx:        ctx,
		cancel:     cancel,
		workspaces: map[string]*space{},
		tokens:     map[string]ident{},
		subs:       map[int]chan model.Update{},
		files:      map[model.Location]fileList{},
	}
	ps, err := workspace.List()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range ps {
		if p.Deleted {
			continue
		}
		if _, err := h.load(p); err != nil {
			return nil, err
		}
	}
	if !cfg.DeferStart {
		h.startLoaded()
	}
	return h, nil
}

// Start runs saved work after the caller has installed the initial plugins.
func (h *Server) Start() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg.DeferStart {
		h.cfg.DeferStart = false
		h.startLoaded()
	}
}

func (h *Server) startLoaded() {
	for _, ws := range h.workspaces {
		h.start(ws)
	}
}

// load reads a workspace and its sessions into the server. Callers hold h.mu.
func (h *Server) load(p workspace.Workspace) (*space, error) {
	ts, err := workspace.Sessions(p.Name)
	if err != nil {
		return nil, err
	}
	ws := &space{p: p, sessions: map[string]*session{}}
	h.workspaces[p.Name] = ws
	for _, t := range ts {
		th := &session{t: t, hasEvents: workspace.HasEvents(ws.p.Name, t.Name)}
		ws.sessions[t.Name] = th
		h.tokens[t.Token] = ident{p.Name, t.Name}
		if len(t.InFlight) > 0 {
			// The server died with this turn running, and its claude process
			// died with it. Say so instead of pretending it finished.
			t.InFlight = nil
			h.event(ws, th, model.Event{Kind: model.EventError,
				Text: "The server stopped during this turn, so it was lost. Send the message again to retry."})
		}
		_ = workspace.SaveSession(p.Name, t)
	}
	h.loadJournal(ws)
	for _, th := range ws.sessions {
		th.state = th.derive()
	}
	return ws, nil
}

// start runs a loaded workspace's queued messages and reads its branches.
// Callers hold h.mu.
func (h *Server) start(ws *space) {
	for _, th := range ws.sessions {
		h.armWake(ws, th)
		h.kick(ws, th)
		h.readBranch(ws, th)
	}
}

// closeWait is how long Close waits for turns to unwind. An agent that does
// not stop must not keep the program from quitting.
var closeWait = 5 * time.Second

// Close cancels every running turn and waits for them to unwind, for
// closeWait at most.
func (h *Server) Close() {
	h.mu.Lock()
	h.cancel()
	h.mu.Unlock()
	done := make(chan struct{})
	go func() { h.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeWait):
	}
	h.mu.Lock()
	h.publish(model.Update{Kind: model.UpdateStopped})
	h.mu.Unlock()
}

// --- workspaces ---

// create makes an empty workspace. Callers hold h.mu.
func (h *Server) create(name, pin string) (*space, error) {
	if _, ok := h.workspaces[name]; ok {
		return nil, fmt.Errorf("workspace %q already exists", name)
	}
	if _, err := os.Stat(workspace.Dir(name)); err == nil {
		return nil, fmt.Errorf("a deleted workspace %q still keeps its data in %s; choose another name", name, workspace.Dir(name))
	}
	p := workspace.Workspace{Name: name, Pin: pin, CreatedAt: time.Now().UTC()}
	if err := workspace.Create(p); err != nil {
		return nil, err
	}
	ws := &space{p: p, sessions: map[string]*session{}}
	h.workspaces[name] = ws
	return ws, nil
}

// SetLocal sets one of model.LocalOptions in a workspace, from the next
// turn of its sessions. An empty value goes back to the setup.
func (h *Server) SetLocal(name, option, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(name)
	if err != nil {
		return err
	}
	o, err := model.LocalOptionNamed(option)
	if err != nil {
		return err
	}
	if err := o.Check(value); err != nil {
		return err
	}
	if _, ok := h.cfg.Agents[value]; o.Agent && value != "" && !ok {
		return fmt.Errorf("no agent %q; the agents are %s, and init.lua adds more", value, strings.Join(slices.Sorted(maps.Keys(h.cfg.Agents)), ", "))
	}
	p := ws.p
	switch option {
	case "coordinator":
		p.Coordinator = value
	case "sessions":
		p.Sessions = value
	case "reopen_compact":
		p.ReopenCompact = value
	case "auto_compact":
		p.AutoCompact = value
	case "textwidth":
		p.TextWidth = value
	}
	if err := workspace.Save(p); err != nil {
		return err
	}
	ws.p = p
	if th, ok := ws.sessions[model.Coordinator]; ok && o.Agent {
		text := fmt.Sprintf("The coordinator runs %s from the next turn.", h.agentOf(ws, th.t))
		if option == "sessions" {
			text = fmt.Sprintf("Sessions run %s from their next turn.", h.agentOf(ws, &workspace.Session{Role: model.RoleSession}))
		}
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: text})
		h.changed(ws, th)
	}
	h.publishWorkspace(ws)
	return nil
}

// Workspaces lists every workspace with a summary.
func (h *Server) Workspaces() []model.WorkspaceView {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]model.WorkspaceView, 0, len(h.workspaces))
	for _, ws := range h.workspaces {
		out = append(out, h.summary(ws))
	}
	slices.SortFunc(out, func(a, b model.WorkspaceView) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (h *Server) workspace(name string) (*space, error) {
	ws, ok := h.workspaces[name]
	if !ok {
		return nil, model.NotFound(fmt.Sprintf("no workspace %q", name))
	}
	return ws, nil
}

func (h *Server) lookup(workspaceName, name string) (*space, *session, error) {
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return nil, nil, err
	}
	th, ok := ws.sessions[name]
	if !ok {
		return nil, nil, model.NotFound(fmt.Sprintf("no session %q in %s", name, workspaceName))
	}
	return ws, th, nil
}

// --- helpers ---

func lastLine(texts ...string) string {
	for _, s := range texts {
		lines := strings.Split(strings.TrimSpace(s), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); l != "" {
				return l
			}
		}
	}
	return "no output"
}

// replyLimit is how much of a reply the server keeps for the board and the
// sessions pane: its start says what the turn came to.
const replyLimit = 300

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
