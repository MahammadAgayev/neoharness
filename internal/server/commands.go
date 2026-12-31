package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/prompts"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// command runs the slash commands that do not work under --print: each turn
// is a new process, so /model and /effort last one turn, and /clear and
// /compact do nothing. It reports whether text was one of them.
func (h *Server) command(ws *space, th *session, text string) (bool, error) {
	f := strings.Fields(text)
	if len(f) == 0 {
		return false, nil
	}
	t := th.t
	switch {
	case (f[0] == "/model" || f[0] == "/effort") && len(f) == 1:
		// Claude Code shows a picker here; under --print the bare command
		// would reach the agent as a message, so say the choice instead.
		h.sayChoice(ws, th, f[0])
		return true, nil
	case f[0] == "/clear" && len(f) == 1:
		return true, h.clear(ws, th)
	case f[0] == "/model" && len(f) == 2:
		t.ModelChoice = f[1]
		if f[1] == "default" {
			t.ModelChoice = ""
		}
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Model " + f[1] + " from the next turn."})
	case f[0] == "/effort" && len(f) == 2:
		if e, ok := h.cfg.Factory(h.agentOf(ws), ws.p, *t).(agent.Efforter); ok && len(e.Efforts()) > 0 && f[1] != "default" && !slices.Contains(e.Efforts(), f[1]) {
			return true, fmt.Errorf("effort is one of %s, or default", strings.Join(e.Efforts(), ", "))
		}
		t.Effort = f[1]
		if f[1] == "default" {
			t.Effort = ""
		}
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Effort " + f[1] + " from the next turn."})
	case strings.HasPrefix(text, "!"):
		return true, h.shell(ws, th, strings.TrimSpace(text[1:]))
	case f[0] == "/compact":
		if !t.Started {
			return true, errors.New("nothing to compact yet")
		}
		focus := strings.Join(f[1:], " ")
		t.AgentTurns = 0
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalWrote})
		// Before what is queued: the agent has not read it yet, so it goes to
		// the compacted session, as a held message of a reopened session does.
		t.Queue = append([]entities.Message{{From: protocol.User, Text: focus, At: time.Now().UTC(), Compact: true, Shown: true}}, t.Queue...)
		h.event(ws, th, protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: strings.TrimSpace(text)})
		h.changed(ws, th)
		h.kick(ws, th)
		return true, nil
	default:
		return false, nil
	}
	h.changed(ws, th)
	return true, nil
}

// shellTimeout stops a `!` command that runs too long.
const shellTimeout = 10 * time.Minute

// shellLimit is how much of a `!` command's output is kept, from the end.
const shellLimit = 30000

// shell runs a `!` command, like Claude Code's shell mode: the output shows
// in the transcript and goes to Claude with the next message. It starts no
// turn. Claude's own `!` does not work under --print.
func (h *Server) shell(ws *space, th *session, command string) error {
	if command == "" {
		return errors.New("write a command after !")
	}
	if h.cfg.Shell == nil {
		return errors.New("! commands are not available")
	}
	id := strconv.FormatInt(time.Now().UnixNano(), 36)
	h.event(ws, th, protocol.Event{Kind: protocol.EventShell, ID: id, Detail: command})
	loc := th.t.Location
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		ctx, cancel := context.WithTimeout(h.ctx, shellTimeout)
		defer cancel()
		out, exit, err := h.cfg.Shell(ctx, loc, command)
		if err != nil {
			out, exit = strings.TrimSpace(out+"\n"+err.Error()), -1
		}
		if len(out) > shellLimit {
			out = "…" + out[len(out)-shellLimit:]
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if th.deleted {
			return
		}
		h.event(ws, th, protocol.Event{Kind: protocol.EventShell, ID: id, Detail: command, Text: out, Exit: exit})
		th.t.Shell = append(th.t.Shell, prompts.Shell(command, out, exit))
		h.changed(ws, th)
	}()
	return nil
}

// clear gives a session a new Claude session. Claude's own /clear does nothing
// under --print: the next turn resumes the same session, so the server does it.
func (h *Server) clear(ws *space, th *session) error {
	if th.canStop() {
		return errors.New("a turn is running; /clear when it ends")
	}
	t := th.t
	th.resetConversation()
	h.pluginEvent(ws, th, "session.cleared", map[string]any{"why": "clear"})
	t.Context, t.Summary = 0, ""
	t.Queue = []entities.Message{}
	t.AgentTurns = 0
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalWrote})
	h.event(ws, th, protocol.Event{Kind: protocol.EventClear, Text: "Cleared. The next message starts a new conversation."})
	h.changed(ws, th)
	return nil
}

// Choices are what /model and /effort of a session take. The agent may ask
// its CLI for the models, so this runs outside the lock.
func (h *Server) Choices(workspaceName, sessionName string) (protocol.Choices, error) {
	h.mu.Lock()
	ws, th, err := h.lookup(workspaceName, sessionName)
	if err != nil {
		h.mu.Unlock()
		return protocol.Choices{}, err
	}
	t := *th.t
	d := h.defaults(ws)
	a := h.cfg.Factory(h.agentOf(ws), ws.p, t)
	h.mu.Unlock()
	c := protocol.Choices{Model: cmp.Or(t.ModelChoice, d.Model), Effort: cmp.Or(t.Effort, d.Effort), Models: []protocol.ModelChoice{}, Efforts: []string{}}
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	if c.Model == "" {
		c.Model = t.Model
		if m, ok := a.(interface {
			DefaultModel(context.Context, string) string
		}); c.Model == "" && ok {
			c.Model = m.DefaultModel(ctx, t.Location.Dir)
		}
	}
	if m, ok := a.(agent.Modeler); ok {
		for _, x := range m.Models(ctx) {
			c.Models = append(c.Models, protocol.ModelChoice{Name: x.Name, Label: x.Label, Version: x.Version, Description: x.Description, Efforts: x.Efforts})
		}
	}
	if e, ok := a.(agent.Efforter); ok {
		c.Efforts = append(c.Efforts, e.Efforts()...)
	}
	return c, nil
}

// sayChoice is what a bare /model or /effort says: the value now, and how
// to change it. The models can take a while, so the note comes after.
func (h *Server) sayChoice(ws *space, th *session, cmd string) {
	workspaceName, sessionName := ws.p.Name, th.t.Name
	go func() {
		c, err := h.Choices(workspaceName, sessionName)
		if err != nil {
			return
		}
		name, arg, now, names := "Model", "<name>", c.Model, []string{}
		for _, m := range c.Models {
			n := m.Name
			if m.Version != "" && m.Version != m.Name {
				n += " (" + m.Version + ")"
			}
			names = append(names, n)
		}
		if cmd == "/effort" {
			name, arg, now, names = "Effort", "<level>", c.Effort, c.Efforts
		}
		s := fmt.Sprintf("%s: %s. %s %s changes it from the next turn", name, cmp.Or(now, "the agent's default"), cmd, arg)
		if len(names) > 0 {
			s += ": " + strings.Join(names, ", ")
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: s + "; " + cmd + " default goes back."})
	}()
}
