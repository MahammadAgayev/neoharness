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
	return h.estimateProgress(h.ctx, ws, th, estimator, req, agentName, t.Model), nil
}

// estimateProgress starts one request. Callers hold h.mu and ensure the slot is free.
func (h *Server) estimateProgress(parent context.Context, ws *space, th *session, estimator agent.ProgressEstimator, req agent.ProgressRequest, agentName, modelName string) *progressRun {
	ctx, cancel := context.WithTimeout(parent, progressTimeout)
	run := &progressRun{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	th.progress = run
	t := th.t
	name := t.Name
	scope := progressScope{req.Conversation, agentName}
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
			if !th.deleted {
				_ = workspace.SaveSessionSnapshot(ws.p.Name, t)
			}
		}
		switch {
		case ctx.Err() != nil:
			run.err = fmt.Errorf("progress estimate: %w", ctx.Err())
		case th.deleted || t.Resolved || h.agentOf(ws, t) != agentName:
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
			t.Progress = run.value
			_ = workspace.SaveSessionSnapshot(ws.p.Name, t)
			v := h.view(ws, th)
			h.publish(model.Update{Kind: model.UpdateSession, Workspace: ws.p.Name, Session: name, View: &v})
		}
	}()
	return run
}

func (h *Server) watchProgress(ctx context.Context, ws *space, th *session, estimator agent.ProgressEstimator, req agent.ProgressRequest, agentName, modelName string) {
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
				if ctx.Err() != nil || th.deleted || th.progressUnsupported == scope || h.agentOf(ws, th.t) != agentName {
					h.mu.Unlock()
					return
				}
				if th.progress == nil && th.derive() == model.StateRunning {
					h.estimateProgress(ctx, ws, th, estimator, req, agentName, modelName)
				}
				h.mu.Unlock()
			}
		}
	}()
}

func (th *session) staleProgress() {
	if th.progress != nil {
		th.progress.cancel()
	}
	if p := th.t.Progress; p != nil && !p.Stale {
		stale := *p
		stale.Stale = true
		th.t.Progress = &stale
	}
}
