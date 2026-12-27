package opencode

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/agentproc"
)

// DefaultModel asks for the workspace's default without creating a session.
func (a *Agent) DefaultModel(ctx context.Context, dir string) string {
	query := url.Values{"location[directory]": {dir}}
	args := append(append([]string{}, a.Command...), "api", "get", "/api/model/default?"+query.Encode())
	// A newly opened location can return null until its model catalog loads.
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ""
			case <-time.After(500 * time.Millisecond):
			}
		}
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		out, err := agentproc.Output(ctx, cmd)
		if err != nil {
			return ""
		}
		var reply struct {
			Data *struct {
				Provider string `json:"providerID"`
				ID       string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(out, &reply) != nil {
			return ""
		}
		if reply.Data != nil && reply.Data.Provider != "" && reply.Data.ID != "" {
			return reply.Data.Provider + "/" + reply.Data.ID
		}
	}
	return ""
}

// Efforts are the levels opencode named for the model in a turn; none
// before the first turn.
func (a *Agent) Efforts() []string {
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	return a.p.efforts[strings.Join(a.Command, "\x00")]
}

// Models are the models opencode named in a turn, else what `opencode
// models` lists. The list depends on the command: a wrapper can route to
// other providers.
func (a *Agent) Models(ctx context.Context) []agent.Model {
	key := strings.Join(a.Command, "\x00")
	a.p.mu.Lock()
	got := a.p.models[key]
	a.p.mu.Unlock()
	if len(got) > 0 {
		return got
	}
	ctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	args := append(append([]string{}, a.Command...), "models")
	out, err := agentproc.Output(ctx, exec.Command(args[0], args[1:]...))
	if err != nil {
		return nil
	}
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.ContainsAny(l, " \t") {
			got = append(got, agent.Model{Name: l})
		}
	}
	if len(got) > 0 {
		a.p.mu.Lock()
		a.p.models[key] = got
		a.p.mu.Unlock()
	}
	return got
}
