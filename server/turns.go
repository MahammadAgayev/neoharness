package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// follow waits on the background work a turn left. When the work ends, the
// agent starts a turn by itself, and that is a turn of the session as one the
// server starts: it shows and ends the same way. A queued message stops
// the wait in kick. Callers hold h.mu and send the change.
func (h *Server) follow(ws *space, th *session) {
	t := th.t
	ctx, cancelCause := context.WithCancelCause(h.ctx)
	cancel := func() { cancelCause(context.Canceled) }
	th.following = true
	th.cancel = cancel
	req := agent.Request{
		Follow:       true,
		Model:        cmp.Or(t.ModelChoice, h.defaults(ws, t).Model),
		Effort:       cmp.Or(t.Effort, h.defaults(ws, t).Effort),
		SystemPrompt: h.systemPrompt(ws, th),
		Conversation: t.Conversation,
		Resume:       t.Started,
		Harness:      agent.Harness{URL: fmt.Sprintf("http://127.0.0.1:%d/mcp", h.cfg.MCPPort), Token: t.Token},
		HarnessOnly:  t.Role == model.RoleCoordinator,
		Cwd:          t.Location.Dir,
	}
	req.OnEvent = func(e agent.Event) {
		h.mu.Lock()
		// The agent's own records start a turn; its subagents' do not, as
		// they go on with the work the last turn started.
		if e.Kind != agent.KindBackground && e.Kind != agent.KindSubagent && e.Parent == "" && th.following {
			th.following = false
			th.busy = true
			th.started, th.interrupted, th.dropped, th.recapped, th.todoTurn = false, false, false, false, false
			h.note(ws, th, model.JournalEntry{Kind: model.JournalStarted})
			th.clock = newTurnClock(h.cfg.TurnTimeout, func() { cancelCause(errTurnTimeout) })
			now := time.Now().UTC()
			t.Turns = append(slices.DeleteFunc(t.Turns, func(at time.Time) bool { return now.Sub(at) > 24*time.Hour }), now)
			h.changed(ws, th)
		}
		h.mu.Unlock()
		h.onAgentEvent(ws, th, e)
	}
	ag := h.cfg.Factory(h.agentOf(ws, t), ws.p, *t)

	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer cancel()
		res, err := ag.Run(ctx, req)
		h.mu.Lock()
		if th.busy {
			h.mu.Unlock()
			h.endTurn(ws, th, ctx, res, err)
			return
		}
		defer h.mu.Unlock()
		th.following, th.cancel, th.background = false, nil, 0
		// The person's message takes the session; its subagents run on
		// unless the work ended.
		if err != nil || res.Background == 0 {
			th.subagents, th.subNames, th.subCalls = nil, nil, nil
		}
		h.changed(ws, th)
		if h.ctx.Err() == nil {
			h.kick(ws, th)
		}
	}()
}

func (h *Server) onAgentEvent(ws *space, th *session, e agent.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	th.started = true
	// The context grows during a turn; the status line follows it in steps of
	// 1% of the window, and the turn's end sets the exact number. The window
	// is known only after the first turn.
	if step := th.t.ContextWindow / 100; step > 0 && e.Tokens >= th.t.Context+step {
		th.t.Context = e.Tokens
		h.changed(ws, th)
	}
	switch e.Kind {
	case agent.KindToolStart:
		if e.Parent != "" && e.ID != "" {
			if th.subCalls == nil {
				th.subCalls = map[string]string{}
			}
			th.subCalls[e.ID] = e.Parent
		}
		h.event(ws, th, model.Event{Kind: model.EventTool, Tool: e.Tool, Detail: e.Detail, ID: e.ID, Parent: e.Parent})
	case agent.KindToolFailed:
		h.event(ws, th, model.Event{Kind: model.EventTool, ID: e.ID, Parent: e.Parent, Exit: 1, Text: e.Text})
	case agent.KindToolDone:
		if th.deleted || e.ID == "" {
			break
		}
		r := model.ToolResult{ID: e.ID, Output: e.Output, File: e.File}
		for _, hk := range e.Hunks {
			r.Hunks = append(r.Hunks, model.Hunk(hk))
		}
		_ = workspace.SaveTool(ws.p.Name, th.t.Name, r)
		done := model.Event{Kind: model.EventToolDone, ID: e.ID, Parent: e.Parent}
		if e.Output != "" {
			done.Rows = strings.Count(strings.TrimSuffix(e.Output, "\n"), "\n") + 1
		}
		for _, hk := range e.Hunks {
			for _, l := range hk.Lines {
				switch {
				case strings.HasPrefix(l, "+"):
					done.Added++
				case strings.HasPrefix(l, "-"):
					done.Removed++
				}
			}
		}
		h.event(ws, th, done)
	case agent.KindTodo:
		if h.cfg.NoTodos {
			break
		}
		was := slices.IndexFunc(th.t.Todos, func(t model.Todo) bool { return t.ID == e.ID && t.State == model.TodoDone })
		th.t.Todos = changeTodo(th.t.Todos, e, !th.todoTurn)
		th.todoTurn = true
		if i := slices.IndexFunc(th.t.Todos, func(t model.Todo) bool { return t.ID == e.ID }); i >= 0 && was < 0 && th.t.Todos[i].State == model.TodoDone {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalDone, Text: th.t.Todos[i].Text})
		}
		h.changed(ws, th)
	case agent.KindBackground:
		th.background = e.Background
		h.changed(ws, th)
	case agent.KindTextDelta:
		h.streamText(ws, th, e.Text)
	case agent.KindAssistantText:
		if e.Parent != "" {
			h.event(ws, th, model.Event{Kind: model.EventText, Text: e.Text, Parent: e.Parent})
			break
		}
		h.endStream(ws, th, false)
		h.event(ws, th, model.Event{Kind: model.EventText, Text: e.Text})
	case agent.KindSubagent:
		if e.Subagent == nil || e.ID == "" {
			break
		}
		sa := e.Subagent
		if th.subNames == nil {
			th.subNames = map[string]string{}
		}
		th.subNames[e.ID] = sa.Name
		if sa.State == agent.SubagentRunning {
			if th.subagents == nil {
				th.subagents = map[string]bool{}
			}
			th.subagents[e.ID] = true
		} else {
			delete(th.subagents, e.ID)
		}
		// The view first: a client shows a subagent as running only once
		// the view lists it.
		h.changed(ws, th)
		h.event(ws, th, model.Event{Kind: model.EventSubagent, ID: e.ID, Subagent: new(model.Subagent(*sa))})
	case agent.KindError:
		h.event(ws, th, model.Event{Kind: model.EventError, Text: e.Text})
	}
}

// changeTodo applies one change to a todo list. A change to an item the list
// never had is dropped: it has no text to show.
func changeTodo(todos []model.Todo, e agent.Event, newTurn bool) []model.Todo {
	// Views already sent out share the old slice.
	todos = slices.Clone(todos)
	i := slices.IndexFunc(todos, func(t model.Todo) bool { return t.ID == e.ID })
	// A done list stays on show until a later turn starts the next one.
	if newTurn && i < 0 && e.Text != "" && !slices.ContainsFunc(todos, func(t model.Todo) bool { return t.State != model.TodoDone }) {
		todos = nil
	}
	switch {
	case e.State == agent.TodoRemoved:
		if i >= 0 {
			todos = slices.Delete(todos, i, i+1)
		}
	case i >= 0:
		if e.Text != "" {
			todos[i].Text = e.Text
		}
		if e.State != "" {
			todos[i].State = model.TodoState(e.State)
		}
	case e.Text != "":
		state := model.TodoState(e.State)
		if state == "" {
			state = model.TodoPending
		}
		todos = append(todos, model.Todo{ID: e.ID, Text: e.Text, State: state})
	}
	return todos
}
