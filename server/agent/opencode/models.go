package opencode

import (
	"context"
	"os/exec"
	"strings"

	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/agentproc"
)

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
