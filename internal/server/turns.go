package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/oneline"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/prompts"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
)

// kick starts a turn if the session has work and nothing stops it.
func (h *Server) kick(ws *space, th *session) {
	t := th.t
	if th.canStop() || t.Resolved || th.f.hold != nil || len(t.Queue) == 0 || t.Location.Host != "" {
		return
	}
	// The agent takes a message while its work runs. The follow ends and
	// kicks again.
	if th.run != nil {
		th.run.interrupt()
		return
	}
	fromUser := slices.ContainsFunc(t.Queue, func(m entities.Message) bool { return m.From == protocol.User })
	if !fromUser && t.AgentTurns >= h.cfg.MaxAgentTurns {
		why := fmt.Sprintf("Paused after %d turns without your input. Write to continue.", t.AgentTurns)
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: why})
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalPaused, Text: why})
		h.changed(ws, th)
		return
	}
	if pct, ok := h.autoCompactDue(ws, th); ok {
		th.autoTried = true
		t.Queue = append([]entities.Message{{From: protocol.User, At: time.Now().UTC(), Compact: true, Shown: true}}, t.Queue...)
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: fmt.Sprintf("Context %d%% full: compacting first.", pct)})
	} else if !fromUser {
		t.AgentTurns++
	}
	// A /compact request is a turn of its own.
	n := len(t.Queue)
	if t.Queue[0].Compact {
		n = 1
	} else if i := slices.IndexFunc(t.Queue, func(m entities.Message) bool { return m.Compact }); i > 0 {
		n = i
	}
	batch := t.Queue[:n:n]
	t.Queue = append([]entities.Message{}, t.Queue[n:]...)
	for i, m := range batch {
		if !m.Shown {
			h.event(ws, th, protocol.Event{Kind: protocol.EventMessage, From: m.From, Text: m.Text})
			batch[i].Shown = true
		}
	}
	t.InFlight = batch
	run := h.newTurnRun(th)
	h.beginTurn(ws, th, run)

	prompt := compose(batch, ws.sessions)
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
	h.runAgent(ws, th, run, agent.Request{Prompt: prompt, Images: h.images(ws, th, batch)})
}

func (h *Server) endTurn(ws *space, th *session, ctx context.Context, res agent.Result, err error) {
	t := th.t
	compact := len(t.InFlight) > 0 && t.InFlight[0].Compact
	batch := t.InFlight
	t.InFlight = nil
	h.denyAll(ws, th, "the turn ended")
	h.endStream(ws, th, true)
	if th.started {
		t.Started = true
	}
	if res.Conversation != "" {
		t.Conversation = res.Conversation
	}
	if len(res.Commands) > 0 {
		t.Commands, t.CommandHelp = res.Commands, res.CommandHelp
	}
	if res.Model != "" {
		if t.Model != "" && res.Model != t.Model {
			t.Context, t.ModelContextWindow, t.LegacyContextWindow = 0, 0, 0
		}
		t.Model = res.Model
	}
	if res.Context > 0 {
		t.Context = res.Context
	}
	if res.ContextWindow > 0 {
		t.ModelContextWindow, t.LegacyContextWindow = res.ContextWindow, 0
	}
	// A failed turn was still paid for.
	t.Cost += res.Cost
	if res.Cost > 0 {
		_ = store.AppendCost(ws.p.Name, protocol.TurnCost{At: time.Now().UTC(), Session: t.Name, Model: t.Model, Cost: res.Cost, Tools: res.Tools})
	}
	h.readBranch(ws, th)
	// failure is why the turn failed; ended says it ended well.
	failure, ended := "", false
	switch {
	case h.ctx.Err() != nil:
		// Shutting down. The next start reports nothing lost, because nothing
		// is in flight on disk any more; say it here while we still can.
		failure = "neoharness stopped during this turn"
		h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: failure})
	case t.Resolved:
		// Cancelled by Resolve; the note already says so.
	case th.interrupted:
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Interrupted."})
		// Claude never saw these messages, so they go again with the new one.
		if !th.started && !th.dropped {
			t.Queue = append(batch, t.Queue...)
		}
		// A stop means stop: what the person queued behind the turn waits
		// for them.
		if th.dropped {
			if len(t.Queue) > 0 {
				h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalPaused, Text: "stopped"})
			}
		}
	case context.Cause(ctx) == errTurnTimeout:
		failure = fmt.Sprintf("the turn ran past %s and was stopped", h.cfg.TurnTimeout)
		h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: failure})
	case err != nil:
		failure = err.Error()
		h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: failure})
	case res.Lost:
		// The agent never saw these messages.
		th.resetConversation()
		h.pluginEvent(ws, th, "session.cleared", map[string]any{"why": "lost"})
		t.Queue = append(batch, t.Queue...)
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "The agent has no record of this conversation, so a new one starts."})
	case res.ExitCode != 0:
		failure = "the agent failed: " + lastLine(res.Stderr, res.Text)
		h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: failure})
	default:
		ended = true
		t.Started = true
		h.event(ws, th, protocol.Event{Kind: protocol.EventTurnEnd, Tools: res.Tools, Tokens: res.Tokens, Background: res.Background})
		switch {
		case compact && strings.TrimSpace(res.Text) == "":
			h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: "/compact got no summary; the conversation is unchanged"})
		case compact:
			t.Summary = strings.TrimSpace(res.Text)
			th.resetConversation()
			h.pluginEvent(ws, th, "session.cleared", map[string]any{"why": "compact"})
			t.Context = 0
			th.autoTried = false
			h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "Compacted. The next message starts a new conversation from the summary above."})
		default:
			t.Summary = ""
		}
	}
	if !compact {
		t.Reply = ""
		if ended {
			t.Reply = oneline.Cut(res.Text, replyLimit)
		}
	}
	switch {
	case failure != "":
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalFailed, Text: failure})
	case ended && !compact:
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalTurn, Text: oneline.Cut(res.Text, replyLimit), Tools: res.Tools})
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
		// Wait on the agent's background work before it starts another turn.
		h.runAgent(ws, th, h.newTurnRun(th), agent.Request{Follow: true})
	}
}

func (h *Server) onAgentEvent(ws *space, th *session, e agent.Event) {
	if !th.started {
		for _, msg := range th.t.InFlight {
			h.pluginEvent(ws, th, "message.sent", map[string]any{"from": msg.From, "text": msg.Text})
		}
	}
	th.started = true
	// The status line follows context growth in steps of 1%; the turn's end
	// sets the exact number.
	if step := h.contextWindow(ws, th.t) / 100; step > 0 && e.Tokens >= th.t.Context+step {
		th.t.Context = e.Tokens
		h.changed(ws, th)
	}
	switch e.Kind {
	case agent.KindToolStart:
		h.pluginEvent(ws, th, "tool.start", map[string]any{"id": e.ID, "tool": e.Tool, "detail": e.Detail})
		if e.Parent != "" && e.ID != "" {
			if th.subCalls == nil {
				th.subCalls = map[string]string{}
			}
			th.subCalls[e.ID] = e.Parent
		}
		h.event(ws, th, protocol.Event{Kind: protocol.EventTool, Tool: e.Tool, Detail: e.Detail, ID: e.ID, Parent: e.Parent})
	case agent.KindToolFailed:
		h.pluginEvent(ws, th, "tool.done", map[string]any{"id": e.ID, "tool": e.Tool, "ok": false})
		h.event(ws, th, protocol.Event{Kind: protocol.EventTool, ID: e.ID, Parent: e.Parent, Exit: 1, Text: e.Text})
	case agent.KindToolDone:
		h.pluginEvent(ws, th, "tool.done", map[string]any{"id": e.ID, "tool": e.Tool, "ok": true})
		if th.deleted || e.ID == "" {
			break
		}
		r := protocol.ToolResult{ID: e.ID, Output: e.Output, File: e.File}
		for _, hk := range e.Hunks {
			r.Hunks = append(r.Hunks, protocol.Hunk(hk))
		}
		_ = store.SaveTool(ws.p.Name, th.t.Name, r)
		done := protocol.Event{Kind: protocol.EventToolDone, ID: e.ID, Parent: e.Parent}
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
		h.pluginEvent(ws, th, "todo.changed", map[string]any{"id": e.ID, "text": e.Text, "state": e.State})
	case agent.KindBackground:
		th.background = e.Background
		h.changed(ws, th)
	case agent.KindCompacted:
		h.event(ws, th, protocol.Event{Kind: protocol.EventNote, Text: "The agent compacted its context."})
	case agent.KindTextDelta:
		h.streamText(ws, th, e.Text)
	case agent.KindAssistantText:
		if e.Parent != "" {
			h.event(ws, th, protocol.Event{Kind: protocol.EventText, Text: e.Text, Parent: e.Parent})
			break
		}
		h.endStream(ws, th, false)
		h.event(ws, th, protocol.Event{Kind: protocol.EventText, Text: e.Text})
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
		h.event(ws, th, protocol.Event{Kind: protocol.EventSubagent, ID: e.ID, Subagent: new(protocol.Subagent(*sa))})
	case agent.KindError:
		h.event(ws, th, protocol.Event{Kind: protocol.EventError, Text: e.Text})
	}
}
