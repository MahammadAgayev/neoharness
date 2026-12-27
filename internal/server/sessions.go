package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
)

// Sessions lists a workspace's sessions by age.
func (h *Server) Sessions(workspaceName string) ([]protocol.SessionView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return nil, err
	}
	return h.views(ws), nil
}

// Events returns the last n transcript events of a session.
func (h *Server) Events(workspaceName, sessionName string, n int) ([]protocol.Event, error) {
	h.mu.Lock()
	_, _, err := h.lookup(workspaceName, sessionName)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return store.Events(workspaceName, sessionName, n)
}

// Tool reads what one tool call of a session returned.
func (h *Server) Tool(workspaceName, sessionName, id string) (protocol.ToolResult, error) {
	h.mu.Lock()
	_, _, err := h.lookup(workspaceName, sessionName)
	h.mu.Unlock()
	if err != nil {
		return protocol.ToolResult{}, err
	}
	r, err := store.Tool(workspaceName, sessionName, id)
	if errors.Is(err, os.ErrNotExist) {
		return r, fmt.Errorf("no result kept for tool call %s", id)
	}
	return r, err
}

// Completions lists what the prompt of a session can complete. The commands
// are the ones the session's last turn reported; before its first turn, those
// of another session. In a folder with too many
// files to send, Files are only those whose path holds query.
func (h *Server) Completions(workspaceName, sessionName, query string) (protocol.Completions, error) {
	h.mu.Lock()
	ws, th, err := h.lookup(workspaceName, sessionName)
	if err != nil {
		h.mu.Unlock()
		return protocol.Completions{}, err
	}
	c := protocol.Completions{Commands: th.t.Commands, CommandHelp: th.t.CommandHelp, Sessions: []string{}}
	loc := th.t.Location
	if len(c.Commands) == 0 {
		c.Commands, c.CommandHelp = h.commandsNear(loc)
	}
	c.Commands, c.CommandHelp = withOwnCommands(c.Commands, c.CommandHelp)
	if a, ok := h.cfg.Factory(h.agentOf(ws), ws.p, *th.t).(agent.TerminalCommander); ok {
		native := a.TerminalCommands()
		for _, name := range slices.Sorted(maps.Keys(native)) {
			if !slices.Contains(c.Commands, name) {
				c.Commands = append(c.Commands, name)
			}
			c.CommandHelp[name] = native[name]
		}
	}
	for _, v := range h.views(ws) {
		if v.Name != sessionName {
			c.Sessions = append(c.Sessions, v.Name)
		}
	}
	h.mu.Unlock()
	if c.Files, c.Many = h.listFiles(loc); c.Many {
		c.Files, c.Query = h.searchFiles(loc, query), query
	}
	if c.Commands == nil {
		c.Commands = []string{}
	}
	return c, nil
}

func (h *Server) commandsNear(loc protocol.Location) ([]string, map[string]string) {
	var other *entities.Session
	for _, ws := range h.workspaces {
		for _, th := range ws.sessions {
			t := th.t
			switch {
			case len(t.Commands) == 0:
			case t.Location == loc:
				return t.Commands, t.CommandHelp
			case other == nil:
				other = t
			}
		}
	}
	if other == nil {
		return nil, nil
	}
	return other.Commands, other.CommandHelp
}

// ownCommands are the slash commands the server runs itself (commands.go),
// whatever the agent lists: opencode lists none of them, and Claude not all.
var ownCommands = map[string]string{
	"model":   "show or change the model, from the next turn",
	"effort":  "show or change the effort, from the next turn",
	"clear":   "start a new conversation",
	"compact": "summarize the conversation and start from the summary",
}

// withOwnCommands adds the commands the server runs itself, after the
// agent's own, with a line about each that has none.
func withOwnCommands(cmds []string, help map[string]string) ([]string, map[string]string) {
	out := slices.Clone(cmds)
	h := maps.Clone(help)
	if h == nil {
		h = map[string]string{}
	}
	for _, n := range []string{"model", "effort", "clear", "compact"} {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
		if h[n] == "" {
			h[n] = ownCommands[n]
		}
	}
	return out, h
}

// listFiles returns a location's files, cached for filesTTL. A failure is
// cached too and shows as no files: a folder that is slow to list must not
// cost its timeout on every Insert.
func (h *Server) listFiles(loc protocol.Location) ([]string, bool) {
	if h.cfg.Files == nil {
		return []string{}, false
	}
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	if f, ok := h.files[loc]; ok && time.Since(f.at) < filesTTL {
		return f.paths, f.many
	}
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	paths, many, err := h.cfg.Files(ctx, loc, "")
	if err != nil || paths == nil {
		paths = []string{}
	}
	h.files[loc] = fileList{at: time.Now(), paths: paths, many: many && err == nil}
	return paths, many && err == nil
}

// searchFiles returns the files of a location whose path holds query.
func (h *Server) searchFiles(loc protocol.Location, query string) []string {
	if query == "" {
		return []string{}
	}
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	paths, _, err := h.cfg.Files(ctx, loc, query)
	if err != nil || paths == nil {
		return []string{}
	}
	return paths
}

// ReadSession returns the last tail events of a session, only those that
// contain query when it is not empty. The caller must say how much it wants:
// a whole transcript can be larger than its context.
func (h *Server) ReadSession(workspaceName, name string, tail int, query string) ([]protocol.Event, error) {
	if tail < 1 || tail > MaxReadTail {
		return nil, fmt.Errorf("tail must be from 1 to %d", MaxReadTail)
	}
	evs, err := h.Events(workspaceName, name, 0)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(query)
	// A tool result is counts for the TUI, not a line a session reads.
	evs = slices.DeleteFunc(evs, func(e protocol.Event) bool {
		return e.Kind == protocol.EventToolDone || !strings.Contains(strings.ToLower(e.From+" "+e.Tool+" "+e.Detail+" "+e.Text), q)
	})
	return evs[max(len(evs)-tail, 0):], nil
}

// --- sessions ---

// OpenSession creates a session in the project's folder and, if brief is not
// empty, sends it as the first message. by is who opens it.
func (h *Server) OpenSession(workspaceName, by, name, brief string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return err
	}
	if err := protocol.ValidName(name); err != nil {
		return err
	}
	if name == protocol.User {
		return fmt.Errorf("%q is reserved", name)
	}
	if _, ok := ws.sessions[name]; ok {
		return fmt.Errorf("session %q already exists in %s; choose another name", name, workspaceName)
	}
	if fi, err := os.Stat(ws.p.Pin); err != nil || !fi.IsDir() {
		return fmt.Errorf("the project folder %q is gone", ws.p.Pin)
	}
	l := protocol.Location{Dir: ws.p.Pin}
	th, err := h.addSession(ws, name, l)
	if err != nil {
		return err
	}
	h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Opened by " + by + " in " + l.String()})
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalOpened, Text: by})
	h.pluginEvent(ws, th, "session.opened", map[string]any{"by": by})
	if strings.TrimSpace(brief) != "" {
		h.enqueue(ws, th, by, brief)
	}
	return nil
}

func (h *Server) addSession(ws *space, name string, l protocol.Location) (*session, error) {
	now := time.Now().UTC()
	t := &entities.Session{
		Name:         name,
		Location:     l,
		Conversation: store.NewID(),
		Token:        store.NewToken(),
		Queue:        []entities.Message{},
		Since:        now,
		CreatedAt:    now,
	}
	if err := store.SaveSession(ws.p.Name, t); err != nil {
		return nil, err
	}
	th := &session{t: t, state: protocol.StateIdle}
	ws.sessions[name] = th
	h.tokens[t.Token] = ident{ws.p.Name, name}
	h.changed(ws, th)
	h.readBranch(ws, th)
	return th, nil
}

// Resolve closes a session. A running turn is cancelled and queued messages
// are dropped.
func (h *Server) Resolve(workspaceName, by, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if !th.t.Resolve() {
		return nil
	}
	th.cancelAsk()
	h.armWake(ws, th)
	th.run.interrupt()
	h.denyAll(ws, th, "the session was resolved")
	h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Resolved by " + by})
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalResolved, Text: by})
	h.pluginEvent(ws, th, "session.resolved", map[string]any{"by": by})
	h.changed(ws, th)
	return nil
}

// Delete removes a session and its transcript for good. A running turn is
// stopped.
func (h *Server) Delete(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	th.deleted = true
	th.cancelAsk()
	th.t.Queue = nil
	if th.wake != nil {
		th.wake.Stop()
	}
	th.run.interrupt()
	h.denyAll(ws, th, "the session was deleted")
	delete(ws.sessions, name)
	delete(h.tokens, th.t.Token)
	// A new session may take the name; it must not take what waited.
	ws.journal = slices.DeleteFunc(ws.journal, func(e protocol.JournalEntry) bool { return e.Session == name })
	_ = store.SaveJournal(workspaceName, ws.journal)
	if err := store.DeleteSession(workspaceName, name); err != nil {
		return err
	}
	h.publish(protocol.Update{Kind: protocol.UpdateDeleted, Workspace: workspaceName, Session: name})
	h.publishWaits()
	h.publishWorkspace(ws)
	return nil
}

// Reopen brings a resolved session back. It keeps its Claude session, so it
// remembers everything before it was resolved.
func (h *Server) Reopen(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if th.t.Reopen() {
		h.recordReopen(ws, th)
	}
	return nil
}

func (h *Server) recordReopen(ws *space, th *session) {
	h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Reopened"})
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalReopened})
	h.changed(ws, th)
}

// autoCompact is the workspace's AutoCompact, else the config's.
func (h *Server) autoCompact(ws *space) int {
	if n, err := strconv.Atoi(ws.p.AutoCompact); err == nil {
		return n
	}
	return h.cfg.AutoCompact
}

// textWidth is the workspace's TextWidth, else the config's.
func (h *Server) textWidth(ws *space) int {
	if n, err := strconv.Atoi(ws.p.TextWidth); err == nil {
		return n
	}
	return h.cfg.TextWidth
}

func (h *Server) contextWindow(ws *space, t *entities.Session) int {
	window := t.ModelContextWindow
	if window <= 0 {
		window = t.LegacyContextWindow
	}
	cap := h.defaults(ws).ContextWindow
	if cap > 0 && (window <= 0 || cap < window) {
		return cap
	}
	return window
}

// autoCompactDue says whether a session's next turn is to be a /compact
// first, and how full its context is. kick asks it, so it runs only
// between turns, with no card or question waiting.
func (h *Server) autoCompactDue(ws *space, th *session) (int, bool) {
	t := th.t
	limit := h.autoCompact(ws)
	window := h.contextWindow(ws, t)
	if limit <= 0 || th.autoTried || !t.Started || window <= 0 || slices.ContainsFunc(t.Queue, func(m entities.Message) bool { return m.Compact }) {
		return 0, false
	}
	pct := t.Context * 100 / window
	return pct, pct >= limit
}
