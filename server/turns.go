package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// kick starts a turn if the session has work and nothing stops it.
func (h *Server) kick(ws *space, th *session) {
	t := th.t
	if t.Location.Host != "" {
		return
	}
	if th.busy || t.Resolved || th.f.hold != nil || len(t.Queue) == 0 {
		return
	}
	// The agent takes a message while its work runs. The follow ends and
	// kicks again.
	if th.following {
		th.cancel()
		return
	}
	fromUser := slices.ContainsFunc(t.Queue, func(m workspace.Message) bool { return m.From == model.User })
	if !fromUser && t.AgentTurns >= h.cfg.MaxAgentTurns {
		why := fmt.Sprintf("Paused after %d turns without your input. Write to continue.", t.AgentTurns)
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: why})
		h.note(ws, th, model.JournalEntry{Kind: model.JournalPaused, Text: why})
		h.changed(ws, th)
		return
	}
	if pct, ok := h.autoCompactDue(ws, th); ok {
		th.autoTried = true
		t.Queue = append([]workspace.Message{{From: model.User, At: time.Now().UTC(), Compact: true, Shown: true}}, t.Queue...)
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: fmt.Sprintf("Context %d%% full: compacting first.", pct)})
	} else if !fromUser {
		t.AgentTurns++
	}
	// A /compact request is a turn of its own.
	n := len(t.Queue)
	if t.Queue[0].Compact {
		n = 1
	} else if i := slices.IndexFunc(t.Queue, func(m workspace.Message) bool { return m.Compact }); i > 0 {
		n = i
	}
	batch := t.Queue[:n:n]
	t.Queue = append([]workspace.Message{}, t.Queue[n:]...)
	for i, m := range batch {
		if !m.Shown {
			h.event(ws, th, model.Event{Kind: model.EventMessage, From: m.From, Text: m.Text})
			batch[i].Shown = true
		}
	}
	t.InFlight = batch
	th.staleProgress()
	th.recapped, th.todoTurn = false, false
	now := time.Now().UTC()
	t.Turns = append(slices.DeleteFunc(t.Turns, func(at time.Time) bool { return now.Sub(at) > 24*time.Hour }), now)

	ctx, cancelCause := context.WithCancelCause(h.ctx)
	cancel := func() { cancelCause(context.Canceled) }
	th.clock = newTurnClock(h.cfg.TurnTimeout, func() { cancelCause(errTurnTimeout) })
	th.busy = true
	th.started = false
	th.interrupted, th.dropped = false, false
	th.cancel = cancel
	h.note(ws, th, model.JournalEntry{Kind: model.JournalStarted})
	h.changed(ws, th)

	prompt := compose(batch, ws.sessions, t.Role == model.RoleCoordinator)
	switch {
	case batch[0].Compact:
		prompt = prompts.Compact(batch[0].Text)
	case t.Summary != "":
		prompt = prompts.Compacted(t.Summary) + "\n\n---\n\n" + prompt
	}
	if len(t.Shell) > 0 && !batch[0].Compact {
		prompt = strings.Join(t.Shell, "\n\n") + "\n\n---\n\n" + prompt
		t.Shell = nil
	}
	if len(t.Edits) > 0 && !batch[0].Compact {
		if notes := h.editNotes(ws, t); len(notes) > 0 {
			prompt = strings.Join(notes, "\n\n") + "\n\n---\n\n" + prompt
		}
	}
	if t.Role == model.RoleCoordinator && !batch[0].Compact {
		if b := h.board(ws); b != "" {
			prompt = b + "\n\n---\n\n" + prompt
		}
	}
	req := agent.Request{
		Prompt:       prompt,
		Images:       h.images(ws, th, batch),
		Model:        cmp.Or(t.ModelChoice, h.defaults(ws, t).Model),
		Effort:       cmp.Or(t.Effort, h.defaults(ws, t).Effort),
		SystemPrompt: h.systemPrompt(ws, th),
		Conversation: t.Conversation,
		Resume:       t.Started,
		Harness:      agent.Harness{URL: fmt.Sprintf("http://127.0.0.1:%d/mcp", h.cfg.MCPPort), Token: t.Token},
		HarnessOnly:  t.Role == model.RoleCoordinator,
		Cwd:          t.Location.Dir,
	}
	req.OnEvent = func(e agent.Event) { h.onAgentEvent(ws, th, e) }
	wsName, name := ws.p.Name, t.Name
	req.Permit = func(ctx context.Context, q agent.Permission) (bool, string) {
		return h.Permission(ctx, wsName, name, q)
	}
	agentName := h.agentOf(ws, t)
	ag := h.cfg.Factory(agentName, ws.p, *t)
	if estimator, ok := ag.(agent.ProgressEstimator); ok && h.cfg.Progress != "off" && !batch[0].Compact {
		req.WatchProgress = func(active context.Context, conversation, modelName string) {
			side := agent.ProgressRequest{Conversation: conversation, Dir: req.Cwd, SystemPrompt: req.SystemPrompt}
			h.watchProgress(active, ws, th, estimator, side, agentName, modelName)
		}
	}

	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer cancel()
		res, err := ag.Run(ctx, req)
		h.endTurn(ws, th, ctx, res, err)
	}()
}

func (h *Server) endTurn(ws *space, th *session, ctx context.Context, res agent.Result, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := th.t
	compact := len(t.InFlight) > 0 && t.InFlight[0].Compact
	batch := t.InFlight
	th.busy = false
	th.cancel = nil
	t.InFlight = nil
	h.denyAll(ws, th, "the turn ended")
	th.clock.stop()
	h.endStream(ws, th, true)
	if th.started {
		t.Started = true
	}
	if res.Conversation != "" {
		if t.Conversation != res.Conversation && t.Progress != nil && t.Progress.Stale {
			t.Progress = nil
		}
		t.Conversation = res.Conversation
	}
	if len(res.Commands) > 0 {
		t.Commands, t.CommandHelp = res.Commands, res.CommandHelp
	}
	if res.Model != "" {
		t.Model = res.Model
	}
	if res.Context > 0 {
		t.Context, t.ContextWindow = res.Context, res.ContextWindow
		if c := h.defaults(ws, t).ContextWindow; c > 0 && c < t.ContextWindow {
			t.ContextWindow = c
		}
	}
	// A failed turn was still paid for.
	t.Cost += res.Cost
	if res.Cost > 0 {
		_ = workspace.AppendCost(ws.p.Name, model.TurnCost{At: time.Now().UTC(), Session: t.Name, Model: t.Model, Cost: res.Cost, Tools: res.Tools})
	}
	h.readBranch(ws, th)
	// failure is why the turn failed; ended says it ended well.
	failure, ended := "", false
	switch {
	case h.ctx.Err() != nil:
		// Shutting down. The next start reports nothing lost, because nothing
		// is in flight on disk any more; say it here while we still can.
		failure = "neoharness stopped during this turn"
		h.event(ws, th, model.Event{Kind: model.EventError, Text: failure})
	case t.Resolved:
		// Cancelled by Resolve; the note already says so.
	case th.interrupted:
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Interrupted."})
		// Claude never saw these messages, so they go again with the new one.
		if !th.started && !th.dropped {
			t.Queue = append(batch, t.Queue...)
		}
		// A stop means stop: what the person queued behind the turn waits
		// for them.
		if th.dropped {
			if len(t.Queue) > 0 {
				h.note(ws, th, model.JournalEntry{Kind: model.JournalPaused, Text: "stopped"})
			}
		}
	case context.Cause(ctx) == errTurnTimeout:
		failure = fmt.Sprintf("the turn ran past %s and was stopped", h.cfg.TurnTimeout)
		h.event(ws, th, model.Event{Kind: model.EventError, Text: failure})
	case err != nil:
		failure = err.Error()
		h.event(ws, th, model.Event{Kind: model.EventError, Text: failure})
	case res.Lost:
		// The agent never saw these messages.
		t.Conversation, t.Started, t.Todos = workspace.NewID(), false, nil
		t.Progress = nil
		t.Queue = append(batch, t.Queue...)
		h.event(ws, th, model.Event{Kind: model.EventNote, Text: "The agent has no record of this conversation, so a new one starts."})
	case res.ExitCode != 0:
		failure = "the agent failed: " + lastLine(res.Stderr, res.Text)
		h.event(ws, th, model.Event{Kind: model.EventError, Text: failure})
	default:
		ended = true
		t.Started = true
		h.event(ws, th, model.Event{Kind: model.EventTurnEnd, Tools: res.Tools, Tokens: res.Tokens, Background: res.Background})
		switch {
		case compact && strings.TrimSpace(res.Text) == "":
			h.event(ws, th, model.Event{Kind: model.EventError, Text: "/compact got no summary; the conversation is unchanged"})
		case compact:
			t.Summary = strings.TrimSpace(res.Text)
			t.Conversation, t.Started, t.Context, t.Todos = workspace.NewID(), false, 0, nil
			t.Progress = nil
			th.autoTried = false
			h.event(ws, th, model.Event{Kind: model.EventNote, Text: "Compacted. The next message starts a new conversation from the summary above."})
		default:
			t.Summary = ""
		}
	}
	if t.Role == model.RoleSession && !compact {
		t.Reply = ""
		if ended {
			t.Reply = oneline.Cut(res.Text, replyLimit)
		}
	}
	switch {
	case failure != "":
		h.note(ws, th, model.JournalEntry{Kind: model.JournalFailed, Text: failure})
	case ended && !compact:
		h.note(ws, th, model.JournalEntry{Kind: model.JournalTurn, Text: oneline.Cut(res.Text, replyLimit), Tools: res.Tools})
	}
	th.background = 0
	if err == nil {
		th.background = res.Background
	}
	if th.background == 0 {
		// The process ends, and with it any subagent that did not say so.
		th.subagents, th.subNames, th.subCalls = nil, nil, nil
	}
	if h.ctx.Err() == nil && th.background > 0 && !t.Resolved {
		h.follow(ws, th)
	}
	h.changed(ws, th)
	if h.ctx.Err() == nil {
		h.kick(ws, th)
	}
}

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
