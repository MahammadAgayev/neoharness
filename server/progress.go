package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

const (
	progressInterval = 30 * time.Second
	progressTimeout  = 20 * time.Second
)

type progressRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	value  *model.Progress
	err    error
}

type progressScope struct{ conversation, agent string }

// RefreshProgress asks on demand, even if automatic estimates are off.
func (h *Server) RefreshProgress(ctx context.Context, workspaceName, name string) (*model.Progress, error) {
	h.mu.Lock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	run, err := h.startProgress(ws, th)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case <-run.done:
		return run.value, run.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// startProgress joins an existing request or starts one while the session is idle.
// Callers hold h.mu. Work never waits for an estimate.
func (h *Server) startProgress(ws *space, th *session) (*progressRun, error) {
	t := th.t
	if h.ctx.Err() != nil || th.derive() != model.StateIdle || t.Location.Host != "" {
		return nil, errors.New("progress is only available in an idle local session")
	}
	if !t.Started {
		return nil, errors.New("send a message before asking for progress")
	}
	if th.askCancel != nil {
		return nil, errors.New("a side question is already running")
	}
	if th.progress != nil {
		if th.progress.ctx.Err() != nil {
			return nil, errors.New("the last progress request is stopping; try again")
		}
		return th.progress, nil
	}
	agentName := h.agentOf(ws, t)
	estimator, ok := h.cfg.Factory(agentName, ws.p, *t).(agent.ProgressEstimator)
	if !ok {
		return nil, agent.ErrProgressUnavailable
	}
	req := agent.ProgressRequest{Conversation: t.Conversation, Dir: t.Location.Dir, SystemPrompt: h.systemPrompt(ws, th)}
	return h.estimateProgress(h.ctx, ws, th, nil, estimator, req, progressScope{t.Conversation, agentName}, t.Model), nil
}

// estimateProgress starts one request. Callers hold h.mu and ensure the slot is free.
func (h *Server) estimateProgress(parent context.Context, ws *space, th *session, turn *turnRun, estimator agent.ProgressEstimator, req agent.ProgressRequest, scope progressScope, modelName string) *progressRun {
	ctx, cancel := context.WithTimeout(parent, progressTimeout)
	run := &progressRun{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	th.progress = run
	t := th.t
	name := t.Name
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer cancel()
		result, err := estimator.EstimateProgress(ctx, req)
		h.mu.Lock()
		defer h.mu.Unlock()
		defer close(run.done)
		th.progress = nil
		now := time.Now().UTC()
		if result.Cost > 0 {
			t.Cost += result.Cost
			_ = workspace.AppendCost(ws.p.Name, model.TurnCost{At: now, Session: name, Model: modelName, Cost: result.Cost, Progress: true})
		}
		switch {
		case ctx.Err() != nil:
			run.err = fmt.Errorf("progress estimate: %w", ctx.Err())
		case th.deleted || t.Resolved || turn != nil && th.run != turn || h.agentOf(ws, t) != scope.agent:
			run.err = errors.New("the session moved on before the estimate arrived")
		case err != nil:
			if errors.Is(err, agent.ErrProgressUnavailable) {
				th.progressUnsupported = scope
			}
			run.err = err
		case result.Percent == nil:
			th.progressUnsupported = progressScope{}
			run.err = errors.New("the model could not estimate this task yet")
		case *result.Percent < 0 || *result.Percent > 99 || result.Left == "":
			run.err = errors.New("the model returned an invalid progress estimate")
		default:
			th.progressUnsupported = progressScope{}
			run.value = &model.Progress{Percent: *result.Percent, Left: oneline.Cut(result.Left, 100), At: now}
		}
		if !th.deleted && result.Cost > 0 {
			_ = workspace.SaveSessionSnapshot(ws.p.Name, t)
		}
		if turn != nil && run.value != nil {
			turn.progress = run.value
			v := h.view(ws, th)
			h.publish(model.Update{Kind: model.UpdateSession, Workspace: ws.p.Name, Session: name, View: &v})
		}
	}()
	return run
}

func (h *Server) startTurnProgress(ws *space, th *session, turn *turnRun, ag agent.Agent, agentName string, source agent.Request, prompt *agent.Prompt) {
	estimator, ok := ag.(agent.ProgressEstimator)
	if h.cfg.Progress == "off" || !ok || turn.compact || prompt == nil || prompt.Conversation == "" || prompt.Context == nil || prompt.Context.Err() != nil {
		return
	}
	ctx := prompt.Context
	req := agent.ProgressRequest{Conversation: prompt.Conversation, Dir: source.Cwd, SystemPrompt: source.SystemPrompt}
	scope := progressScope{req.Conversation, agentName}
	ticks := time.NewTicker(progressInterval)
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer ticks.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks.C:
				h.mu.Lock()
				if ctx.Err() != nil || th.run != turn || th.deleted || th.progressUnsupported == scope || h.agentOf(ws, th.t) != agentName {
					h.mu.Unlock()
					return
				}
				if th.progress == nil && th.askCancel == nil && th.derive() == model.StateRunning {
					h.estimateProgress(ctx, ws, th, turn, estimator, req, scope, prompt.Model)
				}
				h.mu.Unlock()
			}
		}
	}()
}

func (th *session) liveProgress() *model.Progress {
	if th.run == nil {
		return nil
	}
	return th.run.progress
}

func (th *session) cancelProgress() {
	if th.askCancel != nil {
		th.askCancel()
	}
	if th.progress != nil {
		th.progress.cancel()
	}
}
