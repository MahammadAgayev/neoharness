package scripting

import (
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// inProject and onSession are the arguments that say what an action is about.
var (
	inProject = map[string]string{"project": "string?"}
	onSession = map[string]string{"project": "string?", "session": "string?"}
)

// with adds arguments, each a name and a type.
func with(base map[string]string, more ...string) map[string]string {
	m := maps.Clone(base)
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i]] = more[i+1]
	}
	return m
}

func (a *API) sessionActions() []action {
	return []action{
		{protocol.Action{Name: "session.list", Title: "a project's sessions", Args: inProject}, func(c Ctx, args map[string]any) (any, error) {
			p, _, err := where(a.h, c, args)
			if err != nil {
				return nil, err
			}
			views, err := a.h.Sessions(p)
			return append([]protocol.SessionView{}, views...), err
		}},
		{protocol.Action{Name: "session.view", Title: "one session", Args: onSession},
			a.session(func(p, s string, _ map[string]any) (any, error) { return a.view(p, s) })},
		{protocol.Action{Name: "session.events", Title: "recent transcript events", Args: with(onSession, "tail", "number?", "query", "string?")},
			a.session(func(p, s string, args map[string]any) (any, error) {
				tail, _ := args["tail"].(float64)
				if tail == 0 {
					tail = 20
				}
				events, err := a.h.ReadSession(p, s, int(tail), str(args, "query"))
				if events == nil && err == nil {
					events = []protocol.Event{}
				}
				return events, err
			})},
		{protocol.Action{Name: "session.open", Title: "open a session, on a brief if given", Args: with(inProject, "name", "string", "brief", "string?")},
			func(c Ctx, args map[string]any) (any, error) {
				p, _, err := where(a.h, c, args)
				if err != nil {
					return nil, err
				}
				name := str(args, "name")
				if err := a.h.OpenSession(p, protocol.User, name, str(args, "brief")); err != nil {
					return nil, err
				}
				return a.view(p, name)
			}},
		{protocol.Action{Name: "session.send", Title: "write to a session as you", Args: with(onSession, "text", "string")},
			a.session(func(p, s string, args map[string]any) (any, error) {
				return nil, a.h.Send(p, protocol.User, s, str(args, "text"))
			})},
		{protocol.Action{Name: "session.stop", Title: "stop a session's turn", Args: onSession},
			a.session(func(p, s string, _ map[string]any) (any, error) { return nil, a.h.Stop(p, s) })},
		{protocol.Action{Name: "session.resolve", Title: "close a session", Args: onSession},
			a.session(func(p, s string, _ map[string]any) (any, error) { return nil, a.h.Resolve(p, protocol.User, s) })},
		{protocol.Action{Name: "session.reopen", Title: "bring a session back", Args: onSession},
			a.session(func(p, s string, _ map[string]any) (any, error) { return nil, a.h.Reopen(p, s) })},
		{protocol.Action{Name: "sessions.all", Title: "every project and its sessions"},
			func(c Ctx, _ map[string]any) (any, error) {
				if !c.UI {
					return nil, errors.New("sessions.all needs a key or a command in a TUI")
				}
				buf, err := allSessions(a.h, c.Project, time.Now())
				return protocol.UIReply{Effects: []protocol.UIEffect{{Buffer: &buf}}}, err
			}},
	}
}

// session runs fn on the session an action is about.
func (a *API) session(fn func(p, s string, args map[string]any) (any, error)) func(Ctx, map[string]any) (any, error) {
	return func(c Ctx, args map[string]any) (any, error) {
		p, s, err := where(a.h, c, args)
		if err == nil && s == "" {
			err = fmt.Errorf("no session: give session=<name>")
		}
		if err != nil {
			return nil, err
		}
		return fn(p, s, args)
	}
}

func (a *API) view(p, s string) (protocol.SessionView, error) {
	vs, err := a.h.Sessions(p)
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
