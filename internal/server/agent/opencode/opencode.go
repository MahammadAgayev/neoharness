// Package opencode adapts opencode to the agent.Agent interface, through
// `opencode acp`: the Agent Client Protocol, JSON-RPC over stdio.
//
// opencode keeps its own sessions and names them ses_…; the first turn of
// a conversation returns that id, and later turns resume it. The session's
// system prompt and permissions go in as an inline agent named neoharness,
// in OPENCODE_CONFIG_CONTENT, so the person's own config stays untouched.
package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/agentproc"
)

// mode is the inline agent each session runs as.
const mode = "neoharness"

// Provider makes opencode agents. Its agents share the processes it keeps
// between turns.
type Provider struct {
	pool *agentproc.Pool[*conn]

	mu sync.Mutex
	// dir holds the system prompts, which opencode reads from files.
	dir string
	// models and efforts are the choices opencode last named, by command.
	models  map[string][]agent.Model
	efforts map[string][]string
	// costs is each session's running total when its last turn ended:
	// opencode counts from the session's start, across processes.
	costs    map[string]float64
	askCosts map[string]chan struct{}
}

func NewProvider() *Provider {
	return &Provider{pool: agentproc.NewPool[*conn](), models: map[string][]agent.Model{}, efforts: map[string][]string{}, costs: map[string]float64{}}
}

// Agent runs s.Command, which is `opencode` when empty; the agent adds `acp`.
func (p *Provider) Agent(s agent.Settings) agent.Agent {
	cmd := s.Command
	if len(cmd) == 0 {
		cmd = []string{"opencode"}
	}
	return &Agent{Command: cmd, Allow: s.Permissions == "allow", p: p}
}

// Close ends the processes and removes the prompt files.
func (p *Provider) Close() {
	p.pool.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
	}
}

// Agent runs turns through opencode.
type Agent struct {
	// Command is the binary and any leading arguments, such as a wrapper.
	Command []string
	// Allow runs without asking about shell commands and edits.
	Allow bool
	p     *Provider
}

// Run executes one turn.
func (a *Agent) Run(ctx context.Context, req agent.Request) (agent.Result, error) {
	if req.Follow {
		return a.follow(ctx, req), nil
	}
	// A session that another kind of agent started has an id opencode never
	// made; it starts a new conversation.
	if req.Resume && !strings.HasPrefix(req.Conversation, "ses_") {
		return agent.Result{Lost: true}, nil
	}
	cfg, err := a.config(req)
	if err != nil {
		return agent.Result{}, err
	}
	key := strings.Join(append(append([]string{}, a.Command...), req.Cwd, cfg), "\x00")
	var c *conn
	if req.Resume {
		c, _ = a.p.pool.Take(req.Conversation, key)
		// A process that died while it waited gives way to a new one.
		if c != nil && !c.Drain() {
			c.Kill()
			c = nil
		}
	}
	acc := newAccumulator(req.OnEvent)
	if c == nil {
		args := append(append([]string{}, a.Command...), "acp")
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = req.Cwd
		cmd.Env = append(os.Environ(), "OPENCODE_CONFIG_CONTENT="+cfg)
		if c, err = start(cmd, key); err != nil {
			return agent.Result{}, fmt.Errorf("starting %s: %w", args[0], err)
		}
		if res, err := a.open(ctx, c, req, acc); err != nil || res.Lost || res.ExitCode != 0 {
			c.Kill()
			return res, err
		}
	}
	if res, err := a.choose(ctx, c, req); err != nil || res.ExitCode != 0 {
		c.Kill()
		return res, err
	}
	return a.turn(ctx, c, req, acc), nil
}

// open starts or resumes the conversation in a new process.
func (a *Agent) open(ctx context.Context, c *conn, req agent.Request, acc *accumulator) (agent.Result, error) {
	failed := func(err error) (agent.Result, error) {
		if ctx.Err() != nil {
			return agent.Result{}, ctx.Err()
		}
		var rpc *rpcError
		if errors.As(err, &rpc) && strings.Contains(rpc.Message, "session not found") {
			return agent.Result{Lost: true}, nil
		}
		return agent.Result{ExitCode: 1, Stderr: agentproc.Trim(err.Error()+"\n"+c.Stderr.Take(), agentproc.MaxStderr)}, nil
	}
	if _, err := c.call(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, nil); err != nil {
		return failed(err)
	}
	servers := []any{}
	if h := req.Harness; h.URL != "" {
		servers = append(servers, map[string]any{"type": "http", "name": "neoharness", "url": h.URL,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + h.Token}}})
	}
	var raw json.RawMessage
	var err error
	if req.Resume {
		c.session = req.Conversation
		raw, err = c.call(ctx, "session/resume", map[string]any{"sessionId": req.Conversation, "cwd": req.Cwd, "mcpServers": servers}, acc.note)
	} else {
		raw, err = c.call(ctx, "session/new", map[string]any{"cwd": req.Cwd, "mcpServers": servers}, acc.note)
		var r struct {
			SessionID string `json:"sessionId"`
		}
		if err == nil && json.Unmarshal(raw, &r) == nil {
			c.session = r.SessionID
			a.p.mu.Lock()
			a.p.costs[c.session] = 0
			a.p.mu.Unlock()
		}
	}
	if err != nil {
		return failed(err)
	}
	a.learn(c, raw)
	raw, err = c.call(ctx, "session/set_config_option", map[string]any{"sessionId": c.session, "configId": "mode", "value": mode}, acc.note)
	if err != nil {
		return failed(err)
	}
	a.learn(c, raw)
	return agent.Result{}, nil
}

// choose sets the model and effort the request names, when the session
// runs others. A request with no effort goes back to the model's own, as a
// kept process may run one an earlier turn set.
func (a *Agent) choose(ctx context.Context, c *conn, req agent.Request) (agent.Result, error) {
	effort := req.Effort
	if effort == "" && c.effort != "" {
		effort = "default"
	}
	for _, o := range []struct{ id, want, have string }{{"model", req.Model, c.model}, {"effort", effort, c.effort}} {
		if o.want == "" || o.want == o.have {
			continue
		}
		raw, err := c.call(ctx, "session/set_config_option", map[string]any{"sessionId": c.session, "configId": o.id, "value": o.want}, nil)
		if err != nil {
			if ctx.Err() != nil {
				return agent.Result{}, ctx.Err()
			}
			return agent.Result{ExitCode: 1, Stderr: fmt.Sprintf("%s %s: %v", o.id, o.want, err)}, nil
		}
		a.learn(c, raw)
	}
	return agent.Result{}, nil
}

// learn keeps what a session's config options say: the model and effort it
// runs, and the choices of each.
func (a *Agent) learn(c *conn, raw json.RawMessage) {
	var r struct {
		ConfigOptions []struct {
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
			Options      []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	key := strings.Join(a.Command, "\x00")
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	for _, o := range r.ConfigOptions {
		switch o.ID {
		case "model":
			c.model = o.CurrentValue
			var ms []agent.Model
			for _, v := range o.Options {
				ms = append(ms, agent.Model{Name: v.Value, Label: v.Name})
			}
			if len(ms) > 0 {
				a.p.models[key] = ms
			}
		case "effort":
			c.effort = o.CurrentValue
			var es []string
			for _, v := range o.Options {
				if v.Value != "default" {
					es = append(es, v.Value)
				}
			}
			a.p.efforts[key] = es
		}
	}
}

// turn sends the prompt and reads the session's updates until opencode
// answers it.
func (a *Agent) turn(ctx context.Context, c *conn, req agent.Request, acc *accumulator) agent.Result {
	acc.inTurn = true
	costBefore, pendingBefore := a.p.progressCostState(c.session)
	// What the process wrote between turns is not this turn's.
	c.Stderr.Take()
	var blocks []any
	// Images first: the model reads a picture better before the words about it.
	for _, im := range req.Images {
		blocks = append(blocks, map[string]any{"type": "image", "mimeType": im.Type, "data": im.Data})
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": req.Prompt})
	id := c.request("session/prompt", map[string]any{"sessionId": c.session, "prompt": blocks})
	active, stopPrompt := context.WithCancel(ctx)
	if req.OnEvent != nil {
		req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
			Context: active, Conversation: c.session, Model: c.model,
		}})
	}

	var answer message
	answered, exited := false, false
	stopped, kill := ctx.Done(), (<-chan time.Time)(nil)
	for !answered && !exited {
		select {
		case line, open := <-c.Lines():
			if !open {
				exited = true
				break
			}
			var m message
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			switch {
			case m.isResponse(id):
				answer, answered = m, true
			case m.Method == "session/request_permission" && len(m.ID) > 0:
				go a.permit(ctx, c, req, m)
			case m.Method != "" && len(m.ID) > 0:
				_ = c.fail(m.ID, -32601, "not supported")
			case m.Method != "":
				acc.note(m)
			}
		case <-stopped:
			// opencode ends the turn and keeps the session for the next one.
			stopped = nil
			_ = c.notify("session/cancel", map[string]any{"sessionId": c.session})
			kill = time.After(interruptWait)
		case <-kill:
			kill = nil
			c.Kill()
		}
	}
	stopPrompt()
	res := a.result(c, acc)
	if !req.Resume {
		res.Conversation = c.session
	}
	if acc.costSeen {
		knownCost, pending := a.p.progressCostState(c.session)
		total := acc.cost
		if pending != nil || pendingBefore != nil || knownCost != costBefore {
			total = a.settledCost(ctx, req, c.session, pending, total)
		}
		res.Cost = a.p.turnCost(c.session, total)
	}
	var r struct {
		StopReason string `json:"stopReason"`
		Usage      struct {
			TotalTokens int `json:"totalTokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(answer.Result, &r)
	res.Tokens = r.Usage.TotalTokens
	switch {
	case answer.Error != nil:
		res.ExitCode = 1
		res.Stderr = agentproc.Trim(answer.Error.Message+"\n"+res.Stderr, agentproc.MaxStderr)
	case r.StopReason == "refusal":
		res.ExitCode = 1
		res.Stderr = agentproc.Trim("the model refused\n"+res.Stderr, agentproc.MaxStderr)
	}
	a.keep(ctx, c, req, acc, &res, exited)
	return res
}

// result is what the turn's updates say of it.
func (a *Agent) result(c *conn, acc *accumulator) agent.Result {
	acc.flush()
	return agent.Result{
		Text:          acc.text,
		Tools:         acc.count,
		Commands:      acc.commands,
		CommandHelp:   acc.commandHelp,
		Model:         c.model,
		Context:       acc.context,
		ContextWindow: acc.window,
		Stderr:        agentproc.Trim(c.Stderr.Take(), agentproc.MaxStderr),
	}
}

// keep ends a turn's use of the process: it waits for the next turn, unless
// it exited.
func (a *Agent) keep(ctx context.Context, c *conn, req agent.Request, acc *accumulator, res *agent.Result, exited bool) {
	if exited {
		if res.ExitCode = c.ExitCode(); res.ExitCode == 0 {
			res.ExitCode = 1
		}
		c.Kill()
		return
	}
	maps.Copy(c.work, acc.work)
	if len(c.work) > 0 {
		res.Background = a.background(ctx, c, req)
	}
	a.p.pool.Put(c.session, c, idleFor)
}

// permit answers opencode's question before a tool call: a read-only
// command goes ahead, the rest asks the person. opencode remembers no
// "always": the rules stay in one place, the caller's.
func (a *Agent) permit(ctx context.Context, c *conn, req agent.Request, m message) {
	var p struct {
		ToolCall struct {
			Name      string          `json:"name"`
			Kind      string          `json:"kind"`
			RawInput  json.RawMessage `json:"rawInput"`
			Locations []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(m.Params, &p)
	var where []string
	for _, l := range p.ToolCall.Locations {
		where = append(where, l.Path)
	}
	q, readOnly := ask(p.ToolCall.Name, p.ToolCall.Kind, p.ToolCall.RawInput, where, req.Cwd)
	var allow bool
	switch {
	case readOnly:
		allow = true
	case req.Permit != nil:
		allow, _ = req.Permit(ctx, q)
	}
	if ctx.Err() != nil {
		_ = c.reply(m.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
		return
	}
	want := "reject_once"
	if allow {
		want = "allow_once"
	}
	for _, o := range p.Options {
		if o.Kind == want {
			_ = c.reply(m.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.OptionID}})
			return
		}
	}
	_ = c.reply(m.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
}

// shell is opencode's tool that runs a command.
const shell = "shell"

// ask turns opencode's permission question into the caller's terms. An
// "always" covers a command and its subcommand, a file change in the
// session's folder, a fetch's domain, or else the whole tool. where is the
// files the call names, as opencode resolved them; the model's own path can
// be relative to dir. readOnly says the call is a shell command that only
// reads, judged on the command as it runs, not as it shows.
func ask(name, kind string, input json.RawMessage, where []string, dir string) (q agent.Permission, readOnly bool) {
	var in struct {
		Command  string `json:"command"`
		Path     string `json:"path"`
		FilePath string `json:"filePath"`
		URL      string `json:"url"`
	}
	_ = json.Unmarshal(input, &in)
	if name == "" {
		name = kind
	}
	q = agent.Permission{Tool: name, Detail: inputDetail(input)}
	switch {
	case name == shell || name == "bash":
		q.Tool = shell
		q.Scope = agent.CommandScope(in.Command)
		readOnly = agent.ReadOnly(in.Command)
	case kind == "fetch" && in.URL != "":
		if u, err := url.Parse(in.URL); err == nil {
			q.Scope = u.Hostname()
		}
	case kind == "read" || kind == "search" || kind == "think":
		// A tool that only reads is covered as a whole.
		q.Scope = name
	default:
		// Any other tool can change files, so an "always" covers only
		// the folder, and only when every file it names is in it.
		files := where
		if len(files) == 0 {
			file := in.Path + in.FilePath
			if file != "" && !filepath.IsAbs(file) {
				file = filepath.Join(dir, file)
			}
			files = []string{file}
		}
		if files[0] == "" {
			break
		}
		q.Detail = strings.Join(files, " ")
		q.Scope = agent.FolderScope(files[0], dir)
		for _, f := range files[1:] {
			if agent.FolderScope(f, dir) != q.Scope {
				q.Scope = ""
			}
		}
	}
	return q, readOnly
}

// config is the inline opencode config of a session: the neoharness agent,
// its permissions, and the system prompt as instructions, which opencode
// adds to its own prompt. Shell commands and edits ask, unless the agent is set to allow; the rest goes ahead.
func (a *Agent) config(req agent.Request) (string, error) {
	rules := map[string]string{"*": "allow", "bash": "ask", "edit": "ask"}
	if a.Allow {
		rules = map[string]string{"*": "allow"}
	}
	cfg := map[string]any{"agent": map[string]any{mode: map[string]any{
		"description": "a neoharness session",
		"mode":        "primary",
		"permission":  rules,
	}}}
	if req.SystemPrompt != "" {
		path, err := a.p.prompt(req.SystemPrompt)
		if err != nil {
			return "", err
		}
		cfg["instructions"] = []string{path}
	}
	b, err := json.Marshal(cfg)
	return string(b), err
}

// prompt writes a system prompt to a file named by its content, so each
// version has one file and a process keeps reading the one it started with.
func (p *Provider) prompt(text string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dir == "" {
		d, err := os.MkdirTemp("", "neoharness-opencode-")
		if err != nil {
			return "", err
		}
		p.dir = d
	}
	sum := sha256.Sum256([]byte(text))
	path := filepath.Join(p.dir, hex.EncodeToString(sum[:8])+".md")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	return path, os.WriteFile(path, []byte(text), 0o600)
}
