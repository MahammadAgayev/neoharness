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

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// Sessions lists a workspace's sessions: the coordinator first, then by age.
func (h *Server) Sessions(workspaceName string) ([]model.SessionView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return nil, err
	}
	return h.views(ws), nil
}

// Events returns the last n transcript events of a session.
func (h *Server) Events(workspaceName, sessionName string, n int) ([]model.Event, error) {
	h.mu.Lock()
	_, _, err := h.lookup(workspaceName, sessionName)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return workspace.Events(workspaceName, sessionName, n)
}

// Tool reads what one tool call of a session returned.
func (h *Server) Tool(workspaceName, sessionName, id string) (model.ToolResult, error) {
	h.mu.Lock()
	_, _, err := h.lookup(workspaceName, sessionName)
	h.mu.Unlock()
	if err != nil {
		return model.ToolResult{}, err
	}
	r, err := workspace.Tool(workspaceName, sessionName, id)
	if errors.Is(err, os.ErrNotExist) {
		return r, fmt.Errorf("no result kept for tool call %s", id)
	}
	return r, err
}

// Completions lists what the prompt of a session can complete. The commands
// are the ones the session's last turn reported; before its first turn, those
// of another session. In a folder with too many
// files to send, Files are only those whose path holds query.
func (h *Server) Completions(workspaceName, sessionName, query string) (model.Completions, error) {
	h.mu.Lock()
	ws, th, err := h.lookup(workspaceName, sessionName)
	if err != nil {
		h.mu.Unlock()
		return model.Completions{}, err
	}
	c := model.Completions{Commands: th.t.Commands, CommandHelp: th.t.CommandHelp, Sessions: []string{}}
	loc := th.t.Location
	if len(c.Commands) == 0 {
		c.Commands, c.CommandHelp = h.commandsNear(loc)
	}
	c.Commands, c.CommandHelp = withOwnCommands(c.Commands, c.CommandHelp)
	if a, ok := h.cfg.Factory(h.agentOf(ws, th.t), ws.p, *th.t).(agent.TerminalCommander); ok {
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

func (h *Server) commandsNear(loc model.Location) ([]string, map[string]string) {
	var other *workspace.Session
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
func (h *Server) listFiles(loc model.Location) ([]string, bool) {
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
func (h *Server) searchFiles(loc model.Location, query string) []string {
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
func (h *Server) ReadSession(workspaceName, name string, tail int, query string) ([]model.Event, error) {
	if tail < 1 || tail > MaxReadTail {
		return nil, fmt.Errorf("tail must be from 1 to %d", MaxReadTail)
	}
	evs, err := h.Events(workspaceName, name, 0)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(query)
	// A tool result is counts for the TUI, not a line a session reads.
	evs = slices.DeleteFunc(evs, func(e model.Event) bool {
		return e.Kind == model.EventToolDone || !strings.Contains(strings.ToLower(e.From+" "+e.Tool+" "+e.Detail+" "+e.Text), q)
	})
	return evs[max(len(evs)-tail, 0):], nil
}

// --- sessions ---

// OpenSession creates a session in the project's folder and, if brief is not
// empty, sends it as the first message. by is the user or the coordinator.
func (h *Server) OpenSession(workspaceName, by, name, brief string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return err
	}
	if err := model.ValidName(name); err != nil {
		return err
	}
	if name == model.Coordinator || name == model.User {
		return fmt.Errorf("%q is reserved", name)
	}
	if _, ok := ws.sessions[name]; ok {
		return fmt.Errorf("session %q already exists in %s; choose another name", name, workspaceName)
	}
	if fi, err := os.Stat(ws.p.Pin); err != nil || !fi.IsDir() {
		return fmt.Errorf("the project folder %q is gone", ws.p.Pin)
	}
	l := model.Location{Dir: ws.p.Pin}
	th, err := h.addSession(ws, name, model.RoleSession, l)
	if err != nil {
		return err
	}
	h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Opened by " + by + " in " + l.String()})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalOpened, Text: by})
	if strings.TrimSpace(brief) != "" {
		h.enqueue(ws, th, by, brief)
	}
	return nil
}

func (h *Server) addSession(ws *space, name string, role model.Role, l model.Location) (*session, error) {
	now := time.Now().UTC()
	t := &workspace.Session{
		Name:         name,
		Role:         role,
		Location:     l,
		Conversation: workspace.NewID(),
		Token:        workspace.NewToken(),
		Queue:        []workspace.Message{},
		Since:        now,
		CreatedAt:    now,
	}
	if err := workspace.SaveSession(ws.p.Name, t); err != nil {
		return nil, err
	}
	th := &session{t: t, state: model.StateIdle}
	ws.sessions[name] = th
	h.tokens[t.Token] = ident{ws.p.Name, name}
	h.changed(ws, th)
	h.readBranch(ws, th)
	return th, nil
}

// Resolve closes a session. A running turn is cancelled and queued messages
// are dropped. The coordinator cannot be resolved.
func (h *Server) Resolve(workspaceName, by, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if th.t.Role == model.RoleCoordinator {
		return errors.New("the coordinator cannot be resolved")
	}
	if th.t.Resolved {
		return nil
	}
	t := th.t
	t.Resolved = true
	th.staleProgress()
	t.Queue = []workspace.Message{}
	t.WakeAt, t.WakeNote = time.Time{}, ""
	h.armWake(ws, th)
	if th.cancel != nil {
		th.cancel()
	}
	h.denyAll(ws, th, "the session was resolved")
	h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Resolved by " + by})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalResolved, Text: by})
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
	th.staleProgress()
	th.t.Queue = nil
	if th.wake != nil {
		th.wake.Stop()
	}
	if th.cancel != nil {
		th.cancel()
	}
	h.denyAll(ws, th, "the session was deleted")
	delete(ws.sessions, name)
	delete(h.tokens, th.t.Token)
	// A new session may take the name; it must not take what waited.
	ws.journal = slices.DeleteFunc(ws.journal, func(e model.JournalEntry) bool { return e.Session == name })
	_ = workspace.SaveJournal(workspaceName, ws.journal)
	if err := workspace.DeleteSession(workspaceName, name); err != nil {
		return err
	}
	h.publish(model.Update{Kind: model.UpdateDeleted, Workspace: workspaceName, Session: name})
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
	if th.t.Resolved {
		h.reopen(ws, th, "")
	}
	return nil
}

// reopen brings a resolved session back; by names who did, empty for the
// person.
func (h *Server) reopen(ws *space, th *session, by string) {
	th.t.Resolved = false
	th.t.AgentTurns = 0
	text := "Reopened"
	if by != "" {
		text = "Reopened by " + by
	}
	h.event(ws, th, model.Event{Kind: model.EventNote, Text: text})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalReopened, Text: by})
	h.changed(ws, th)
}

// reopenMode is the workspace's ReopenCompact, else the config's.
func (h *Server) reopenMode(ws *space) string {
	for _, m := range []string{ws.p.ReopenCompact, h.cfg.ReopenCompact} {
		if m != "" {
			return m
		}
	}
	return ReopenAsk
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

// autoCompactDue says whether a session's next turn is to be a /compact
// first, and how full its context is. kick asks it, so it runs only
// between turns, with no card or question waiting.
func (h *Server) autoCompactDue(ws *space, th *session) (int, bool) {
	t := th.t
	limit := h.autoCompact(ws)
	if limit <= 0 || th.autoTried || !t.Started || t.ContextWindow <= 0 || slices.ContainsFunc(t.Queue, func(m workspace.Message) bool { return m.Compact }) {
		return 0, false
	}
	pct := t.Context * 100 / t.ContextWindow
	return pct, pct >= limit
}

// compactReopened readies a session the coordinator reopened, before its
// message is queued. Every turn sends the whole context again, so a session
// past CompactWarn is costly to go on with: it compacts first, or the
// message waits for the person to choose.
func (h *Server) compactReopened(ws *space, th *session) {
	t := th.t
	if h.cfg.CompactWarn <= 0 || t.ContextWindow <= 0 || !t.Started || th.busy {
		return
	}
	pct := t.Context * 100 / t.ContextWindow
	if pct < h.cfg.CompactWarn {
		return
	}
	switch h.reopenMode(ws) {
	case ReopenOff:
	case ReopenCompact:
		t.Queue = append(t.Queue, workspace.Message{From: model.User, At: time.Now().UTC(), Compact: true, Shown: true})
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: fmt.Sprintf("Context %d%% full: compacting before the coordinator's message.", pct)})
	default:
		// The person chooses here; auto compact does not choose for them.
		th.autoTried = true
		q := fmt.Sprintf("context %d%% full · /compact first, or send the message as is", pct)
		h.note(ws, th, model.JournalEntry{Kind: model.JournalPaused, Text: q})
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Paused: " + q + "."})
	}
}

// Recap keeps where a session's work stands, for the person to read when
// they come back, and for the coordinator's board.
func (h *Server) Recap(workspaceName, name, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	th.t.Recap, th.t.RecapAt = oneline.Cut(text, replyLimit), time.Now().UTC()
	th.recapped = true
	h.note(ws, th, model.JournalEntry{Kind: model.JournalRecap, Text: th.t.Recap})
	h.changed(ws, th)
	return nil
}
