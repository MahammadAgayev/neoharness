package server

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// firstSession is the session a new project starts with when the config
// names none.
const firstSession = "builder"

// OpenFolder is the project of a folder: the workspace pinned to it, the one
// used last when there are more, or a new one with one session.
func (h *Server) OpenFolder(dir string) (protocol.WorkspaceView, error) {
	dir, err := realFolder(dir)
	if err != nil {
		return protocol.WorkspaceView{}, err
	}
	here, err := os.Stat(dir)
	if err != nil {
		return protocol.WorkspaceView{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var ws *space
	for _, w := range h.workspaces {
		// The same folder, not the same text: macOS paths ignore case.
		if pin, err := os.Stat(w.p.Pin); err != nil || !os.SameFile(pin, here) {
			continue
		}
		if ws == nil || lastMoved(w).After(lastMoved(ws)) || lastMoved(w).Equal(lastMoved(ws)) && w.p.Name < ws.p.Name {
			ws = w
		}
	}
	if ws == nil {
		if ws, err = h.create(h.freeName(entities.Workspace{Pin: dir}.ID()), dir); err != nil {
			return protocol.WorkspaceView{}, err
		}
		// A folder of the same name changes the others' labels.
		for _, w := range h.workspaces {
			h.publishWorkspace(w)
		}
	}
	if len(ws.sessions) == 0 {
		if _, err := h.addSession(ws, cmp.Or(h.cfg.FirstSession, firstSession), protocol.Location{Dir: dir}); err != nil {
			return protocol.WorkspaceView{}, err
		}
	}
	return h.summary(ws), nil
}

// realFolder is a folder's absolute path without symlinks, as a
// project keeps it.
func realFolder(dir string) (string, error) {
	abs, err := filepath.Abs(expandHome(dir))
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", abs)
	}
	return filepath.EvalSymlinks(abs)
}

// freeName is id, or id with a number: two paths can have the same one, as
// /a/b-c and /a/b/c do. One whose data is still on disk is taken too. Callers
// hold h.mu.
func (h *Server) freeName(id string) string {
	for i, name := 2, id; ; i++ {
		_, taken := h.workspaces[name]
		if _, err := os.Stat(store.Dir(name)); err != nil && !taken {
			return name
		}
		name = fmt.Sprintf("%s-%d", id, i)
	}
}

// lastMoved is when a session of the workspace last changed its state.
// UpdatedAt does not say it: a server start saves every session.
func lastMoved(ws *space) time.Time {
	var at time.Time
	for _, th := range ws.sessions {
		if th.t.Since.After(at) {
			at = th.t.Since
		}
	}
	return at
}

// DataDir is the absolute folder of a project's data, "" for no project.
func (h *Server) DataDir(workspace string) string { return store.DataDir(workspace) }
