package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// A run can wait on background work before it owns an active turn. Its
// identity keeps output from an earlier run out of a newer one.
type turnRun struct {
	id      string
	plugins protocol.PluginState
	prompt  atomic.Pointer[agent.Prompt]
	ask     agent.AskRequest
	agent   agent.Agent
	ctx     context.Context
	cancel  context.CancelCauseFunc
	clock   *turnClock
	compact bool
}

func (h *Server) newTurnRun(th *session) *turnRun {
	ctx, cancel := context.WithCancelCause(h.ctx)
	th.run = &turnRun{id: store.NewID(), ctx: ctx, cancel: cancel}
	th.run.compact = len(th.t.InFlight) > 0 && th.t.InFlight[0].Compact
	return th.run
}

func (h *Server) beginTurn(ws *space, th *session, run *turnRun) {
	th.started, th.interrupted, th.dropped = false, false, false
	th.cancelAsk()
	now := time.Now().UTC()
	th.t.Turns = append(slices.DeleteFunc(th.t.Turns, func(at time.Time) bool { return now.Sub(at) > 24*time.Hour }), now)
	run.clock = newTurnClock(h.cfg.TurnTimeout, func() { run.cancel(errTurnTimeout) })
	th.holdTurnClock()
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalStarted})
	h.changed(ws, th)
	h.pluginEvent(ws, th, "turn.start", map[string]any{"turn": run.id,
		"model": cmp.Or(th.t.ModelChoice, h.defaults(ws).Model), "agent": h.agentOf(ws)})
}

func (th *session) holdTurnClock() {
	if th.run != nil {
		th.run.clock.hold(len(th.perms) > 0)
	}
}

func (run *turnRun) interrupt() {
	if run != nil {
		run.cancel(context.Canceled)
	}
}

func (th *session) resetConversation() {
	th.t.Conversation, th.t.Started = store.NewID(), false
	th.t.ConversationPlugins = nil
	th.pluginConversation = ""
	th.cancelAsk()
}

func (h *Server) runAgent(ws *space, th *session, run *turnRun, req agent.Request) {
	t := th.t
	defaults := h.defaults(ws)
	req.Model, req.Effort = cmp.Or(t.ModelChoice, defaults.Model), cmp.Or(t.Effort, defaults.Effort)
	req.SystemPrompt, req.Cwd = h.systemPrompt(ws, th), t.Location.Dir
	req.Conversation, req.Resume = t.Conversation, t.Started
	req.Harness = agent.Harness{URL: fmt.Sprintf("http://127.0.0.1:%d/mcp", h.cfg.MCPPort), Token: t.Token}
	wsName, name := ws.p.Name, t.Name
	req.Permit = func(ctx context.Context, q agent.Permission) (bool, string) {
		return h.Permission(ctx, wsName, name, q)
	}
	ag := th.agent
	if !req.Follow {
		ag = h.cfg.Factory(h.agentOf(ws), ws.p, *t)
	}
	th.agent, run.agent = ag, ag
	run.ask = agent.AskRequest{
		Conversation: req.Conversation, Dir: req.Cwd, SystemPrompt: req.SystemPrompt, Model: req.Model, Effort: req.Effort,
	}
	req.OnEvent = func(e agent.Event) {
		prompt := e.Kind == agent.KindPromptStarted
		if prompt && e.Prompt != nil {
			run.prompt.Store(e.Prompt)
		}
		if !prompt || req.Follow {
			h.mu.Lock()
			defer h.mu.Unlock()
			if th.run != run {
				return
			}
			// Background records and subagents do not start the next turn.
			if run.clock == nil && e.Parent == "" && e.Kind != agent.KindBackground && e.Kind != agent.KindSubagent {
				h.beginTurn(ws, th, run)
			}
			if !prompt {
				h.onAgentEvent(ws, th, e)
				return
			}
		}
	}
	readContext := h.turnContext
	var target protocol.PluginTarget
	if readContext != nil && !req.Follow && !run.compact {
		target = pluginTarget(ws, th)
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer run.cancel(context.Canceled)
		if target.Project != "" {
			ctx, cancel := context.WithTimeout(run.ctx, 2*time.Second)
			notes := readContext(ctx, target)
			cancel()
			if len(notes) > 0 {
				req.Prompt = strings.Join(notes, "\n\n") + "\n\n---\n\n" + req.Prompt
			}
		}
		var (
			res agent.Result
			err error
		)
		if target.Project != "" && run.ctx.Err() != nil {
			err = run.ctx.Err()
		} else {
			res, err = ag.Run(run.ctx, req)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if th.run != run {
			return
		}
		if run.clock != nil {
			why := "done"
			switch {
			case th.interrupted || th.t.Resolved || run.ctx.Err() == context.Canceled:
				why = "stopped"
			case err != nil || res.ExitCode != 0 || res.Lost || run.ctx.Err() != nil:
				why = "failed"
			}
			h.pluginEvent(ws, th, "turn.done", map[string]any{"turn": run.id, "why": why,
				"seconds": time.Since(th.t.Since).Seconds(), "cost": res.Cost, "reply": res.Text, "background": res.Background})
		}
		th.run = nil
		run.clock.stop()
		if run.clock != nil {
			h.endTurn(ws, th, run.ctx, res, err)
		} else {
			th.background = 0
			// A message can take over the session while its subagents run on.
			if err != nil || res.Background == 0 {
				th.subagents, th.subNames, th.subCalls = nil, nil, nil
			}
		}
		h.changed(ws, th)
		if h.ctx.Err() == nil {
			h.kick(ws, th)
		}
	}()
}
