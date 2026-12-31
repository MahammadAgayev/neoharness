// Package scripting is what a plugin, the shell and a key can ask of the
// server, as Neovim's API is over its core, and the named signals they can
// wait for. It knows no Lua: internal/lua turns Lua values into the arguments
// of these functions. A new function for plugins starts here, and then gets
// its name in internal/lua.
package scripting

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// API is the functions over one server.
type API struct {
	h       Server
	actions map[string]action
}

func New(h Server) *API {
	a := &API{h: h, actions: map[string]action{}}
	for _, b := range slices.Concat(a.projectActions(), a.sessionActions(), a.permissionActions()) {
		b.Where = "server"
		a.actions[b.Name] = b
	}
	return a
}

// Commands are the ex commands of the built-in actions. No config turns them
// off.
var Commands = map[string]string{"sessions all": "sessions.all"}

// Actions are the built-in actions.
func (a *API) Actions() []protocol.Action {
	var out []protocol.Action
	for _, b := range a.actions {
		out = append(out, b.Action)
	}
	return out
}

// Has says that name is a built-in action.
func (a *API) Has(name string) bool { _, ok := a.actions[name]; return ok }

// Call checks the arguments of a built-in action and runs it.
func (a *API) Call(c Ctx, name string, args map[string]any) (any, error) {
	b, ok := a.actions[name]
	if !ok {
		return nil, fmt.Errorf("no built-in action %q", name)
	}
	if err := actionargs.Check(name, b.Args, args); err != nil {
		return nil, err
	}
	return b.run(c, args)
}

// Server is what the API and the Lua engine need of the server.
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
	// DataDir is the absolute folder of a project's data, "" for no project.
	DataDir(workspace string) string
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

// Context is the request the action runs for.
func (c Ctx) Context() context.Context {
	if c.Request == nil {
		return context.Background()
	}
	return c.Request
}

func str(args map[string]any, k string) string {
	s, _ := args[k].(string)
	return s
}

// where is the project and session an action is about: its arguments, or
// else where it runs from.
func where(h Server, c Ctx, args map[string]any) (string, string, error) {
	p, s := str(args, "project"), str(args, "session")
	// A person names a project by its label.
	for _, w := range h.Workspaces() {
		if p != "" && p == w.Label {
			p = w.Name
			break
		}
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

// action is a built-in action: what lists show of it, and what it runs.
type action struct {
	protocol.Action
	run func(Ctx, map[string]any) (any, error)
}
