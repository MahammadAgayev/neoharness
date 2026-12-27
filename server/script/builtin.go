package script

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// Server is what the built-in actions and signals need of the server.
type Server interface {
	Workspaces() []model.WorkspaceView
	Sessions(workspace string) ([]model.SessionView, error)
	OpenSession(workspace, by, name, brief string) error
	Send(workspace, from, to, text string, images ...[]byte) error
	Stop(workspace, name string) error
	Resolve(workspace, by, name string) error
	Reopen(workspace, name string) error
	Answer(workspace, name, id string, d model.Decision, msg string) error
	Artifacts(workspace string) ([]model.Artifact, error)
	ReadArtifact(workspace, name string) (model.Artifact, string, error)
	EditArtifact(workspace, name, text, baseText string, base int, force bool) (model.Artifact, string, error)
	Subscribe() (<-chan model.Update, func())
	ReadSession(workspace, name string, tail int, query string) ([]model.Event, error)
	AskConversation(context.Context, model.PluginTarget, string, string, json.RawMessage, time.Duration) (json.RawMessage, error)
	SetWidgets(project, session string, widgets []model.Widget)
	PluginNotice(project, text string)
	PluginJournal(model.PluginTarget, string) error
	PluginState(target model.PluginTarget, plugin, key string) (json.RawMessage, error)
	SetPluginState(target model.PluginTarget, plugin, key, life string, value json.RawMessage) error
	PluginContext(model.PluginTarget) model.PluginTarget
	PluginTurnContext(model.PluginTarget) context.Context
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
	model.Action
	fn func(Ctx, map[string]any) (any, error)
}

func str(args map[string]any, k string) string {
	s, _ := args[k].(string)
	return s
}

// where is the project and session an action is about: its arguments, or
// else where it runs from.
func where(c Ctx, args map[string]any) (string, string, error) {
	p, s := str(args, "project"), str(args, "session")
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
			p, s, err := where(c, args)
			if err == nil && s == "" {
				err = fmt.Errorf("no session: give session=<name>")
			}
			if err != nil {
				return nil, err
			}
			return fn(p, s, args)
		}
	}
	answer := func(d model.Decision) func(Ctx, map[string]any) (any, error) {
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
	view := func(p, s string) (model.SessionView, error) {
		vs, err := h.Sessions(p)
		for _, v := range vs {
			if v.Name == s {
				return v, err
			}
		}
		if err == nil {
			err = fmt.Errorf("no session %q", s)
		}
		return model.SessionView{}, err
	}
	list := []builtin{
		{model.Action{Name: "project.list", Title: "every project"}, func(Ctx, map[string]any) (any, error) {
			return h.Workspaces(), nil
		}},
		{model.Action{Name: "session.list", Title: "a project's sessions", Args: in}, func(c Ctx, args map[string]any) (any, error) {
			p, _, err := where(c, args)
			if err != nil {
				return nil, err
			}
			views, err := h.Sessions(p)
			return append([]model.SessionView{}, views...), err
		}},
		{model.Action{Name: "session.view", Title: "one session", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return view(p, s) })},
		{model.Action{Name: "session.events", Title: "recent transcript events", Args: with(on, "tail", "number?", "query", "string?")},
			session(func(p, s string, args map[string]any) (any, error) {
				tail, _ := args["tail"].(float64)
				if tail == 0 {
					tail = 20
				}
				events, err := h.ReadSession(p, s, int(tail), str(args, "query"))
				if events == nil && err == nil {
					events = []model.Event{}
				}
				return events, err
			})},
		{model.Action{Name: "session.open", Title: "open a session, on a brief if given", Args: with(in, "name", "string", "brief", "string?")},
			func(c Ctx, args map[string]any) (any, error) {
				p, _, err := where(c, args)
				if err != nil {
					return nil, err
				}
				name := str(args, "name")
				if err := h.OpenSession(p, model.User, name, str(args, "brief")); err != nil {
					return nil, err
				}
				return view(p, name)
			}},
		{model.Action{Name: "session.send", Title: "write to a session as you", Args: with(on, "text", "string")},
			session(func(p, s string, args map[string]any) (any, error) {
				return nil, h.Send(p, model.User, s, str(args, "text"))
			})},
		{model.Action{Name: "session.stop", Title: "stop a session's turn", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Stop(p, s) })},
		{model.Action{Name: "session.resolve", Title: "close a session", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Resolve(p, model.User, s) })},
		{model.Action{Name: "session.reopen", Title: "bring a session back", Args: on},
			session(func(p, s string, _ map[string]any) (any, error) { return nil, h.Reopen(p, s) })},
		{model.Action{Name: "permission.allow", Title: "allow what a session asks", Args: on}, answer(model.Allow)},
		{model.Action{Name: "permission.always", Title: "allow it always", Args: on}, answer(model.Always)},
		{model.Action{Name: "permission.deny", Title: "deny it, with a reason if given", Args: with(on, "reason", "string?")}, answer(model.Deny)},
		{model.Action{Name: "artifact.list", Title: "a project's artifacts", Args: in}, func(c Ctx, args map[string]any) (any, error) {
			p, _, err := where(c, args)
			if err != nil {
				return nil, err
			}
			return h.Artifacts(p)
		}},
		{model.Action{Name: "artifact.read", Title: "an artifact's text", Args: with(in, "name", "string")}, func(c Ctx, args map[string]any) (any, error) {
			p, _, err := where(c, args)
			if err != nil {
				return nil, err
			}
			a, text, err := h.ReadArtifact(p, str(args, "name"))
			return map[string]any{"artifact": a, "text": text}, err
		}},
		{model.Action{Name: "artifact.write", Title: "write an artifact as you", Args: with(in, "name", "string", "text", "string")},
			func(c Ctx, args map[string]any) (any, error) {
				p, _, err := where(c, args)
				if err != nil {
					return nil, err
				}
				base := 0
				if a, _, err := h.ReadArtifact(p, str(args, "name")); err == nil {
					base = a.Version
				}
				a, _, err := h.EditArtifact(p, str(args, "name"), str(args, "text"), "", base, true)
				return a, err
			}},
	}
	out := map[string]builtin{}
	for _, b := range list {
		b.Where = "hub"
		out[b.Name] = b
	}
	return out
}
