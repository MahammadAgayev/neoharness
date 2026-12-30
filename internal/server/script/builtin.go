package script

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/pages"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Server is what the built-in actions and signals need of the server.
type Server interface {
	Workspaces() []protocol.WorkspaceView
	Cost(workspace string) (protocol.CostReport, error)
	Sessions(workspace string) ([]protocol.SessionView, error)
	OpenSession(workspace, by, name, brief string) error
	Send(workspace, from, to, text string, images ...[]byte) error
	Stop(workspace, name string) error
	Resolve(workspace, by, name string) error
	Reopen(workspace, name string) error
	Answer(workspace, name, id string, d protocol.Decision, msg string) error
	Subscribe() (<-chan protocol.Update, func())
	ReadSession(workspace, name string, tail int, query string) ([]protocol.Event, error)
	AskConversation(context.Context, protocol.PluginTarget, string, string, json.RawMessage, time.Duration) (json.RawMessage, error)
	SetWidgets(project, session string, widgets []protocol.Widget)
	PluginNotice(project, text string)
	PluginJournal(protocol.PluginTarget, string) error
	PluginState(target protocol.PluginTarget, plugin, key string) (json.RawMessage, error)
	SetPluginState(target protocol.PluginTarget, plugin, key, life string, value json.RawMessage) error
	PluginContext(protocol.PluginTarget) protocol.PluginTarget
	PluginTurnContext(protocol.PluginTarget) context.Context
}

// Ctx is where an action runs from.
type Ctx struct {
	Project string `json:"project,omitempty"`
	Session string `json:"session,omitempty"`
	Kind    string `json:"-"`
	// UI says a TUI calls.
	UI        bool            `json:"-"`
	Request   context.Context `json:"-"`
	UIOptions map[string]any  `json:"-"`
}

func (c Ctx) request() context.Context {
	if c.Request == nil {
		return context.Background()
	}
	return c.Request
}

type builtin struct {
	protocol.Action
	fn func(Ctx, map[string]any) (any, error)
}

func str(args map[string]any, k string) string {
	s, _ := args[k].(string)
	return s
}

// where is the project and session an action is about: its arguments, or
// else where it runs from.
func where(h Server, c Ctx, args map[string]any) (string, string, error) {
	p, s := str(args, "project"), str(args, "session")
	if p != "" {
		p = projectID(h, p)
	}
	if p == "" {
		p = c.Project
	}
	if s == "" {
		s = c.Session
	}
	if p == "" {
		return "", "", fmt.Errorf("no project: give project=<name>")
	}
	return p, s, nil
}

// projectID is the id of a project a person named by its label, such as api.
func projectID(h Server, name string) string {
	ws := h.Workspaces()
	if slices.ContainsFunc(ws, func(w protocol.WorkspaceView) bool { return w.Name == name }) {
		return name
	}
	if i := slices.IndexFunc(ws, func(w protocol.WorkspaceView) bool { return w.Label == name }); i >= 0 {
		return ws[i].Name
	}
	return name
}

func builtins(h Server) map[string]builtin {
	in := map[string]string{"project": "string?"}
	on := map[string]string{"project": "string?", "session": "string?"}
	with := func(base map[string]string, more ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i]] = more[i+1]
		}
		return m
	}
	// session runs fn on the session an action is about.
	session := func(fn func(p, s string, args map[string]any) (any, error)) func(Ctx, map[string]any) (any, error) {
		return func(c Ctx, args map[string]any) (any, error) {
			p, s, err := where(h, c, args)
			if err == nil && s == "" {
				err = fmt.Errorf("no session: give session=<name>")
			}
			if err != nil {
				return nil, err
			}
			return fn(p, s, args)
		}
	}
	answer := func(d protocol.Decision) func(Ctx, map[string]any) (any, error) {
		return session(func(p, s string, args map[string]any) (any, error) {
			vs, err := h.Sessions(p)
			if err != nil {
				return nil, err
			}
			for _, v := range vs {
				if v.Name == s && v.Permission != nil {
					return nil, h.Answer(p, s, v.Permission.ID, d, str(args, "reason"))
				}
			}
			return nil, fmt.Errorf("%s asks no permission", s)
		})
	}
	view := func(p, s string) (protocol.SessionView, error) {
		vs, err := h.Sessions(p)
		for _, v := range vs {
			if v.Name == s {
				return v, err
			}
		}
		if err == nil {
			err = fmt.Errorf("no session %q", s)
		}
		return protocol.SessionView{}, err
	}
	list := []builtin{
		{protocol.Action{Name: "project.list", Title: "every project"}, func(Ctx, map[string]any) (any, error) {
			return h.Workspaces(), nil
		}},
		{protocol.Action{Name: "project.cost", Title: "what a project cost, or every project", Args: with(in, "all", "boolean?")}, func(c Ctx, args map[string]any) (any, error) {
			if all, _ := args["all"].(bool); all {
				return h.Cost("")
			}
			p, _, err := where(h, c, args)
			if err != nil {
				return nil, err
			}
			return h.Cost(p)
		}},
		{protocol.Action{Name: "session.list", Title: "a project's sessions", Args: in}, func(c Ctx, args map[string]any) (any, error) {
			p, _, err := where(h, c, args)
			if err != nil {
				return nil, err
			}
			views, err := h.Sessions(p)
			return append([]protocol.SessionView{}, views...), err
		}},
		{protocol.Action{Name: "session.view", Title: "one session", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return view(p, s) })},
		{protocol.Action{Name: "session.events", Title: "recent transcript events", Args: with(on, "tail", "number?", "query", "string?")},
			session(func(p, s string, args map[string]any) (any, error) {
				tail, _ := args["tail"].(float64)
				if tail == 0 {
					tail = 20
				}
				events, err := h.ReadSession(p, s, int(tail), str(args, "query"))
				if events == nil && err == nil {
					events = []protocol.Event{}
				}
				return events, err
			})},
		{protocol.Action{Name: "session.open", Title: "open a session, on a brief if given", Args: with(in, "name", "string", "brief", "string?")},
			func(c Ctx, args map[string]any) (any, error) {
				p, _, err := where(h, c, args)
				if err != nil {
					return nil, err
				}
				name := str(args, "name")
				if err := h.OpenSession(p, protocol.User, name, str(args, "brief")); err != nil {
					return nil, err
				}
				return view(p, name)
			}},
		{protocol.Action{Name: "session.send", Title: "write to a session as you", Args: with(on, "text", "string")},
			session(func(p, s string, args map[string]any) (any, error) {
				return nil, h.Send(p, protocol.User, s, str(args, "text"))
			})},
		{protocol.Action{Name: "session.stop", Title: "stop a session's turn", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Stop(p, s) })},
		{protocol.Action{Name: "session.resolve", Title: "close a session", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Resolve(p, protocol.User, s) })},
		{protocol.Action{Name: "session.reopen", Title: "bring a session back", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Reopen(p, s) })},
		{protocol.Action{Name: "permission.allow", Title: "allow what a session asks", Args: on}, answer(protocol.Allow)},
		{protocol.Action{Name: "permission.always", Title: "allow it always", Args: on}, answer(protocol.Always)},
		{protocol.Action{Name: "permission.deny", Title: "deny it, with a reason if given", Args: with(on, "reason", "string?")}, answer(protocol.Deny)},
	}
	for _, p := range pages.All {
		list = append(list, builtin{protocol.Action{Name: p.Name, Title: p.Title}, func(c Ctx, _ map[string]any) (any, error) {
			if !c.UI {
				return nil, fmt.Errorf("%s needs a key or a command in a TUI", p.Name)
			}
			page, err := p.Draw(h, c.Project, time.Now())
			return protocol.UIReply{Effects: []protocol.UIEffect{{Page: &page}}}, err
		}})
	}
	out := map[string]builtin{}
	for _, b := range list {
		b.Where = "server"
		out[b.Name] = b
	}
	return out
}
