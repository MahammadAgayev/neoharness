package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/agentproc"
	"github.com/MahammadAgayev/neoharness/server/procgroup"
)

const progressPrompt = `Estimate progress toward the current user's task from this conversation. Do not do any work. Reply with only a JSON object: {"percent":0,"left":"what remains"}. Use an integer from 0 to 99 and at most 12 words for what remains. If there is no clear task or not enough evidence, reply {"percent":null,"left":""}.`

func (a *Agent) EstimateProgress(ctx context.Context, req agent.ProgressRequest) (result agent.ProgressEstimate, err error) {
	answer, err := a.Ask(ctx, agent.AskRequest{
		Conversation: req.Conversation, Dir: req.Dir, SystemPrompt: req.SystemPrompt, Prompt: progressPrompt,
	})
	result.Cost = answer.Cost
	if err != nil {
		return result, err
	}
	var estimate struct {
		Percent *int
		Left    string
	}
	if json.Unmarshal(answer.JSON, &estimate) != nil {
		return result, errors.New("the model did not return a progress estimate")
	}
	words := strings.Fields(estimate.Left)
	result.Percent = estimate.Percent
	result.Left = strings.Join(words[:min(12, len(words))], " ")
	return result, nil
}

func (a *Agent) Ask(ctx context.Context, req agent.AskRequest) (result agent.AskResult, err error) {
	conversation := req.Conversation
	if !strings.HasPrefix(conversation, "ses_") {
		return result, agent.ErrProgressUnavailable
	}
	p := a.p
	p.mu.Lock()
	if ctx.Err() != nil {
		p.mu.Unlock()
		return result, ctx.Err()
	}
	if p.progressCosts == nil {
		p.progressCosts = make(map[string]chan struct{})
	}
	if p.progressCosts[conversation] != nil {
		p.mu.Unlock()
		return result, errors.New("a progress estimate is already running")
	}
	done := make(chan struct{})
	p.progressCosts[conversation] = done
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if cost, ok := p.costs[conversation]; ok {
			p.costs[conversation] = cost + result.Cost
		}
		delete(p.progressCosts, conversation)
		close(done)
		p.mu.Unlock()
	}()

	cfg, err := a.config(agent.Request{SystemPrompt: req.SystemPrompt})
	if err != nil {
		return result, err
	}
	prompt := req.Prompt
	if len(req.Schema) > 0 {
		prompt += "\nReturn only a JSON object matching this schema:\n" + string(req.Schema)
	}
	body, _ := json.Marshal(map[string]string{"prompt": prompt})
	path := sessionPath(conversation) + "/generate"
	raw, err := a.sessionAPI(ctx, req.Dir, cfg, "post", path, "--data", string(body))
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			message := strings.TrimSpace(string(exit.Stderr) + " " + string(raw))
			lower := strings.ToLower(message)
			if strings.Contains(lower, "404") || strings.Contains(lower, "unknown command") {
				return result, fmt.Errorf("%w: OpenCode's generate endpoint is unavailable for this session", agent.ErrProgressUnavailable)
			}
			if message != "" {
				err = errors.New(agentproc.Trim(message, 200))
			}
		}
		return result, fmt.Errorf("OpenCode side question: %w", err)
	}
	var reply struct {
		Data *struct {
			Text string
			Cost float64
		}
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Data == nil || reply.Data.Cost < 0 {
		return result, errors.New("OpenCode returned an invalid generation response")
	}
	result.Cost = reply.Data.Cost
	result.JSON = json.RawMessage(reply.Data.Text)
	return result, nil
}

func sessionPath(conversation string) string {
	return "/api/session/" + url.PathEscape(conversation)
}

func (a *Agent) sessionAPI(ctx context.Context, dir, cfg string, args ...string) ([]byte, error) {
	command := append(append(append([]string{}, a.Command...), "api", "--standalone"), args...)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	cmd.Env = append(os.Environ(), "OPENCODE_CONFIG_CONTENT="+cfg)
	procgroup.Isolate(cmd)
	cmd.Cancel = func() error { return procgroup.Kill(cmd) }
	return cmd.Output()
}

func (p *Provider) progressCostState(conversation string) (float64, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.costs[conversation], p.progressCosts[conversation]
}

func (a *Agent) settledCost(ctx context.Context, req agent.Request, conversation string, pending <-chan struct{}, total float64) float64 {
	// ACP may omit a side question's charge from its total. Read the stored
	// total once any overlapping estimate has stopped.
	if pending != nil {
		<-pending
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	cfg, err := a.config(req)
	if err != nil {
		return total
	}
	raw, err := a.sessionAPI(ctx, req.Cwd, cfg, "get", sessionPath(conversation))
	var reply struct {
		Data struct{ Cost float64 }
	}
	if err == nil && json.Unmarshal(raw, &reply) == nil {
		return max(total, reply.Data.Cost)
	}
	return total
}

func (p *Provider) turnCost(conversation string, total float64) float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	was, ok := p.costs[conversation]
	p.costs[conversation] = max(was, total)
	if !ok {
		return 0
	}
	return max(0, total-was)
}
