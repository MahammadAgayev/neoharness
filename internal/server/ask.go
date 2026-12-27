package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/workspace"
)

func (h *Server) AskConversation(ctx context.Context, target protocol.PluginTarget, plugin, question string, schema json.RawMessage, timeout time.Duration) (json.RawMessage, error) {
	h.mu.Lock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if h.ctx.Err() != nil || th.deleted || th.t.Resolved || th.t.Location.Host != "" {
		h.mu.Unlock()
		return nil, errors.New("unavailable")
	}
	if th.askCancel != nil {
		h.mu.Unlock()
		return nil, errors.New("busy")
	}
	var req agent.AskRequest
	var ag agent.Agent
	parent := h.ctx
	if run := th.run; target.Turn != "" || run != nil && run.clock != nil {
		if run == nil || target.Turn != "" && run.id != target.Turn || run.ctx.Err() != nil || run.compact {
			h.mu.Unlock()
			return nil, errors.New("ended")
		}
		if th.derive() != protocol.StateRunning {
			h.mu.Unlock()
			return nil, errors.New("busy")
		}
		target.Turn = run.id
		ag, req, parent = run.agent, run.ask, run.ctx
		if p := run.prompt.Load(); p != nil {
			req.Conversation, req.Model = p.Conversation, cmp.Or(p.Model, req.Model)
			if p.Context != nil {
				parent = p.Context
			}
		}
	} else {
		if th.derive() != protocol.StateIdle || !th.t.Started {
			h.mu.Unlock()
			return nil, errors.New("unavailable")
		}
		t := th.t
		defaults := h.defaults(ws)
		ag = h.cfg.Factory(h.agentOf(ws), ws.p, *t)
		req = agent.AskRequest{Conversation: t.Conversation, Dir: t.Location.Dir, SystemPrompt: h.systemPrompt(ws, th),
			Model: cmp.Or(t.ModelChoice, t.Model, defaults.Model), Effort: cmp.Or(t.Effort, defaults.Effort)}
	}
	asker, ok := ag.(agent.ConversationAsker)
	if !ok || parent.Err() != nil || req.Conversation == "" {
		h.mu.Unlock()
		return nil, errors.New("unavailable")
	}
	req.Prompt, req.Schema = question, schema
	askCtx, cancel := context.WithTimeout(parent, timeout)
	unlink := context.AfterFunc(ctx, cancel)
	th.askCancel = cancel
	h.wg.Add(1)
	h.mu.Unlock()
	defer h.wg.Done()
	defer cancel()
	defer unlink()
	result, err := asker.Ask(askCtx, req)
	h.mu.Lock()
	defer h.mu.Unlock()
	th.askCancel = nil
	if result.Cost > 0 && !math.IsInf(result.Cost, 0) {
		th.t.Cost += result.Cost
		_ = workspace.AppendCost(ws.p.Name, protocol.TurnCost{At: time.Now().UTC(), Session: th.t.Name, Model: req.Model, Cost: result.Cost, Plugin: plugin})
		if !th.deleted {
			_ = workspace.SaveSessionSnapshot(ws.p.Name, th.t)
		}
	}
	switch {
	case askCtx.Err() == context.DeadlineExceeded:
		return nil, errors.New("timeout")
	case askCtx.Err() != nil || th.deleted || th.t.Resolved || target.Turn != "" && (th.run == nil || th.run.id != target.Turn):
		return nil, errors.New("ended")
	case errors.Is(err, agent.ErrAskUnavailable):
		return nil, errors.New("unavailable")
	case err != nil:
		return nil, err
	}
	return result.JSON, nil
}

func (th *session) cancelAsk() {
	if th.askCancel != nil {
		th.askCancel()
	}
}
