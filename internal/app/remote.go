package app

import (
	"context"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Client is the part of serverapi the TUI uses. An interface so tests can drive
// the UI without a server.
type Client interface {
	Workspaces() ([]protocol.WorkspaceView, error)
	OpenFolder(dir string) (protocol.WorkspaceView, error)
	SetLocal(name, option, agent string) error
	Plugins() (protocol.PluginUI, error)
	Sessions(workspace string) ([]protocol.SessionView, error)
	OpenSession(workspace, name, brief string) error
	Events(workspace, session string, tail int) ([]protocol.Event, error)
	Tool(workspace, session, id string) (protocol.ToolResult, error)
	Choices(workspace, session string) (protocol.Choices, error)
	Completions(workspace, session, query string) (protocol.Completions, error)
	Info() (serverapi.Info, error)
	Send(workspace, session, text string, images ...[]byte) error
	SendFromTerminal(workspace, session, text string, images ...[]byte) (protocol.TerminalCommand, error)
	SendNow(workspace, session, text string, images ...[]byte) error
	Stop(workspace, session string) error
	TakeBack(workspace, session string) error
	Unqueue(workspace, session string, at time.Time) error
	Resolve(workspace, session string) error
	Delete(workspace, session string) error
	Reopen(workspace, session string) error
	Answer(workspace, session, id string, d protocol.Decision, msg string) error
	Waits() ([]protocol.Wait, error)
	Dismiss(workspace, session, id string) error
	Updates(ctx context.Context) (<-chan protocol.Update, error)
}

var _ Client = (*serverapi.Client)(nil)

// Server is what the TUI does to the server process beyond its API.
type Server struct {
	// Start starts the server again when it stops answering.
	Start func() error
	// Restart stops the server and starts the one of this binary.
	Restart func() error
	// Version is the commit of the binary Restart starts; a server of another one
	// restarts on it. Not this process's own commit: after an update a TUI
	// still runs the old binary, and would restart the new server without end.
	Version func() string
}

// remote is the server as the app sees it: the calls to it, and what it said
// last about the open project.
type remote struct {
	Client
	proc Server
	// workspace is the open project, "" before one opens.
	workspaces []protocol.WorkspaceView
	workspace  string
	sessions   map[string]protocol.SessionView
	order      []string
	// stopping are the sessions the person stopped here, until their turn ends.
	stopping map[string]bool
	// waits is what waits for the person in this project, oldest first.
	waits   []protocol.Wait
	offline bool
	// newer is this binary's version while the server runs another: the server
	// restarts on it once no turn runs.
	newer string
}

// project is the view of the open project; false when none is.
func (r *remote) project() (protocol.WorkspaceView, bool) {
	i := slices.IndexFunc(r.workspaces, func(p protocol.WorkspaceView) bool { return p.Name == r.workspace })
	if i < 0 {
		return protocol.WorkspaceView{}, false
	}
	return r.workspaces[i], true
}

// label is the name to show for a workspace.
func (r *remote) label(workspace string) string {
	for _, p := range r.workspaces {
		if p.Name == workspace {
			return p.Shown()
		}
	}
	return workspace
}

// lastSession is the open session that moved last, or else the last resolved
// one; empty when the project has none.
func (r *remote) lastSession() string {
	better := func(v, than protocol.SessionView) bool {
		if r, s := v.State == protocol.StateResolved, than.State == protocol.StateResolved; r != s {
			return s
		}
		return v.Since.After(than.Since)
	}
	last := ""
	for _, n := range r.order {
		if last == "" || better(r.sessions[n], r.sessions[last]) {
			last = n
		}
	}
	return last
}

// listOrder is the sessions in display order: open ones by age, resolved last.
func (r *remote) listOrder() []string {
	var open, done []string
	for _, n := range r.order {
		if r.sessions[n].State == protocol.StateResolved {
			done = append(done, n)
		} else {
			open = append(open, n)
		}
	}
	return append(open, done...)
}

func (r *remote) waitIndex(key string) int {
	return slices.IndexFunc(r.waits, func(w protocol.Wait) bool { return waitKey(w) == key })
}

func (r *remote) running() int {
	n := 0
	for _, w := range r.workspaces {
		n += w.Live
	}
	return n
}

// setSessions is the open project's sessions, as the server lists them.
func (r *remote) setSessions(vs []protocol.SessionView) {
	r.sessions, r.order = map[string]protocol.SessionView{}, nil
	for _, v := range vs {
		r.setSession(v)
	}
}

// setSession takes a session's new view, and gives the one before it.
func (r *remote) setSession(v protocol.SessionView) (old protocol.SessionView, had bool) {
	old, had = r.sessions[v.Name]
	r.sessions[v.Name] = v
	if !had {
		r.order = append(r.order, v.Name)
	}
	return old, had
}

func (r *remote) dropSession(name string) {
	delete(r.sessions, name)
	r.order = slices.DeleteFunc(r.order, func(n string) bool { return n == name })
}

// setProject takes a project's new view.
func (r *remote) setProject(v protocol.WorkspaceView) {
	i := slices.IndexFunc(r.workspaces, func(p protocol.WorkspaceView) bool { return p.Name == v.Name })
	if i < 0 {
		r.workspaces = append(r.workspaces, v)
	} else {
		r.workspaces[i] = v
	}
}

// stopTurn stops the turn of a session of the open project.
func (r *remote) stopTurn(name string) error {
	if r.stopping == nil {
		r.stopping = map[string]bool{}
	}
	r.stopping[name] = true
	err := r.Stop(r.workspace, name)
	if err != nil {
		delete(r.stopping, name)
	}
	return err
}
