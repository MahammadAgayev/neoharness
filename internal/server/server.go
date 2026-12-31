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

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/options"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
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
// agent its workspace runs.
type AgentFactory func(name string, p entities.Workspace, t entities.Session) agent.Agent

// FileLister lists the files in a location, relative to its folder: all of
// them, or with a query only those whose path holds it. many says there are
// too many to list, and the folder must be searched.
type FileLister func(ctx context.Context, l protocol.Location, query string) (paths []string, many bool, err error)

// BranchReader reads the git branch of a location; empty outside a
// repository.
type BranchReader func(ctx context.Context, l protocol.Location) (string, error)

// ShellRunner runs a command line in a location's folder, in the user's
// shell, and returns stdout and stderr together with the exit code.
type ShellRunner func(ctx context.Context, l protocol.Location, command string) (out string, exit int, err error)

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
	// Agents are the agents of the config, by name, and Agent names the
	// one sessions run. A workspace can choose another with SetLocal.
	Agents        map[string]Defaults
	Agent         string
	MaxAgentTurns int
	TurnTimeout   time.Duration
	// DeferStart lets the caller install plugins before running saved work.
	DeferStart bool
	// Files lists a session's folder for `@` completion. Nil lists nothing.
	Files FileLister
	// Branch reads a session's git branch for the status line. Nil reads
	// nothing.
	Branch BranchReader
	// Shell runs `!` commands. Nil refuses them.
	Shell ShellRunner
	// AutoCompact is the context percent at which a session compacts before
	// its next turn; 0 never. A workspace can choose another with SetLocal.
	AutoCompact int
	// TextWidth is the widest column of reading text in the clients; 0 is
	// the full width. A workspace can choose another with SetLocal.
	TextWidth int
	// FirstSession is the name of the session a new project starts with;
	// empty is firstSession.
	FirstSession string
}

// Server is the running state of every workspace.
type Server struct {
	pluginPrompts []string
	turnContext   func(context.Context, protocol.PluginTarget) []string
	pluginUI      protocol.PluginUI
	cfg           Config

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu         sync.Mutex
	workspaces map[string]*space
	tokens     map[string]ident
	subs       map[int]chan protocol.Update
	nextSub    int
	nextPerm   int
	// journalSeq is the last Seq a journal entry got, in any workspace.
	journalSeq int64
	// lastWaits is the waits list as last published.
	lastWaits []protocol.Wait
	// saveNotice is when the clients last heard of a failed save.
	saveNotice time.Time

	filesMu sync.Mutex
	files   map[protocol.Location]fileList
}

type fileList struct {
	at    time.Time
	paths []string
	many  bool
}

type space struct {
	p        entities.Workspace
	sessions map[string]*session
	// journal is the workspace's journal, oldest first.
	journal []protocol.JournalEntry
}

type pending struct {
	protocol.Permission
	done chan protocol.Decision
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
		subs:       map[int]chan protocol.Update{},
		files:      map[protocol.Location]fileList{},
	}
	ps, err := store.List()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range ps {
		// A project from before names were paths moves to its ID. When it
		// cannot, it keeps its name, and the next start tries again.
		if p.Pin != "" && !strings.HasPrefix(p.Name, p.ID()) {
			p, _ = store.Rename(p, h.freeName(p.ID()))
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

// SetSettings takes the agents, AutoCompact and TextWidth of cfg, from each
// session's next turn. A turn that runs keeps its agent.
func (h *Server) SetSettings(cfg Config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Factory, h.cfg.Agents, h.cfg.Agent = cfg.Factory, cfg.Agents, cfg.Agent
	h.cfg.AutoCompact, h.cfg.TextWidth, h.cfg.FirstSession = cfg.AutoCompact, cfg.TextWidth, cfg.FirstSession
	for _, ws := range h.workspaces {
		h.publishWorkspace(ws)
		for _, th := range ws.sessions {
			v := h.view(ws, th)
			h.publish(protocol.Update{Kind: protocol.UpdateSession, Workspace: ws.p.Name, Session: th.t.Name, View: &v})
		}
	}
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
func (h *Server) load(p entities.Workspace) (*space, error) {
	ts, err := store.Sessions(p.Name)
	if err != nil {
		return nil, err
	}
	ws := &space{p: p, sessions: map[string]*session{}}
	h.workspaces[p.Name] = ws
	for _, t := range ts {
		th := &session{t: t}
		ws.sessions[t.Name] = th
		h.tokens[t.Token] = ident{p.Name, t.Name}
		if len(t.InFlight) > 0 {
			// The server died with this turn running, and its claude process
			// died with it. Say so instead of pretending it finished.
			t.InFlight = nil
			h.event(ws, th, protocol.Event{Kind: protocol.EventError,
				Text: "The server stopped during this turn, so it was lost. Send the message again to retry."})
		}
		h.saved(p.Name, store.SaveSession(p.Name, t))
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
	h.publish(protocol.Update{Kind: protocol.UpdateStopped})
	h.mu.Unlock()
}

// --- workspaces ---

// create makes an empty workspace. Callers hold h.mu.
func (h *Server) create(name, pin string) (*space, error) {
	if _, ok := h.workspaces[name]; ok {
		return nil, fmt.Errorf("workspace %q already exists", name)
	}
	if _, err := os.Stat(store.Dir(name)); err == nil {
		return nil, fmt.Errorf("a deleted workspace %q still keeps its data in %s; choose another name", name, store.Dir(name))
	}
	p := entities.Workspace{Name: name, Pin: pin, CreatedAt: time.Now().UTC()}
	if err := store.Create(p); err != nil {
		return nil, err
	}
	ws := &space{p: p, sessions: map[string]*session{}}
	h.workspaces[name] = ws
	return ws, nil
}

// SetLocal sets one of options.All in a workspace, from the next
// turn of its sessions. An empty value goes back to the setup.
func (h *Server) SetLocal(name, option, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(name)
	if err != nil {
		return err
	}
	o, err := options.Named(option)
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
	case "agent":
		p.Agent = value
	case "auto_compact":
		p.AutoCompact = value
	case "textwidth":
		p.TextWidth = value
	}
	if err := store.Save(p); err != nil {
		return err
	}
	ws.p = p
	h.publishWorkspace(ws)
	return nil
}

// Workspaces lists every workspace with a summary.
func (h *Server) Workspaces() []protocol.WorkspaceView {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]protocol.WorkspaceView, 0, len(h.workspaces))
	for _, ws := range h.workspaces {
		out = append(out, h.summary(ws))
	}
	slices.SortFunc(out, func(a, b protocol.WorkspaceView) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (h *Server) workspace(name string) (*space, error) {
	ws, ok := h.workspaces[name]
	if !ok {
		return nil, protocol.NotFound(fmt.Sprintf("no workspace %q", name))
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
		return nil, nil, protocol.NotFound(fmt.Sprintf("no session %q in %s", name, workspaceName))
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

// replyLimit is how much of a reply the server keeps for the journal and the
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
