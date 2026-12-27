package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/procgroup"
)

func (a *Agent) Ask(ctx context.Context, req agent.AskRequest) (agent.AskResult, error) {
	if req.Conversation == "" {
		return agent.AskResult{}, agent.ErrAskUnavailable
	}
	args := append(append([]string{}, a.Command...), "-p", "--output-format", "json",
		"--resume", req.Conversation, "--fork-session", "--no-session-persistence",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "",
		"--disable-slash-commands", "--json-schema", string(req.Schema))
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	args = append(args, "--", req.Prompt)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = req.Dir
	cmd.WaitDelay = time.Second
	procgroup.Isolate(cmd)
	cmd.Cancel = func() error { return procgroup.Kill(cmd) }
	out, err := cmd.Output()
	var reply struct {
		JSON   json.RawMessage `json:"structured_output"`
		Cost   float64         `json:"total_cost_usd"`
		Failed bool            `json:"is_error"`
	}
	parseErr := json.Unmarshal(out, &reply)
	r := agent.AskResult{JSON: reply.JSON, Cost: reply.Cost}
	switch {
	case ctx.Err() != nil:
		return r, ctx.Err()
	case err != nil:
		return r, err
	case parseErr != nil || reply.Failed:
		return r, errors.New("Claude did not return a structured answer")
	}
	return r, nil
}
