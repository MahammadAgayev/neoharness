package server

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// firstSession is the session a new project starts with.
const firstSession = "main"

// OpenFolder is the project of a folder: the workspace pinned to it, the one
// used last when there are more, or a new one with one session.
func (h *Server) OpenFolder(dir string) (model.WorkspaceView, error) {
	dir, err := realFolder(dir)
	if err != nil {
		return model.WorkspaceView{}, err
	}
	here, err := os.Stat(dir)
	if err != nil {
		return model.WorkspaceView{}, err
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
		if ws, err = h.create(h.freeName(filepath.Base(dir)), dir); err != nil {
			return model.WorkspaceView{}, err
		}
	}
	if len(ws.sessions) == 0 {
		if _, err := h.addSession(ws, firstSession, model.RoleSession, model.Location{Dir: dir}); err != nil {
			return model.WorkspaceView{}, err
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

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// freeName makes a workspace name from a folder's that no workspace has, a
// deleted one included: its data is still on disk. Callers hold h.mu.
func (h *Server) freeName(base string) string {
	base = strings.Trim(notName.ReplaceAllString(strings.ToLower(base), "-"), "-")
	// A name holds 40 characters; the rest is for the number.
	base = strings.Trim(base[:min(len(base), 36)], "-")
	if base == "" {
		base = "project"
	}
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		_, taken := h.workspaces[name]
		if _, err := os.Stat(workspace.Dir(name)); err != nil && !taken {
			return name
		}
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

// holder is the session that holds a document the person starts: the
// coordinator, or without one the open session that moved last. Empty when
// there is none. Callers hold h.mu.
func holder(ws *space) string {
	if _, ok := ws.sessions[model.Coordinator]; ok {
		return model.Coordinator
	}
	var last *session
	for _, th := range ws.sessions {
		if !th.t.Resolved && (last == nil || th.t.Since.After(last.t.Since)) {
			last = th
		}
	}
	if last == nil {
		return ""
	}
	return last.t.Name
}

// OpenCoordinator gives a project its coordinator, which it makes the first
// time.
func (h *Server) OpenCoordinator(workspaceName string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return err
	}
	if _, ok := ws.sessions[model.Coordinator]; ok {
		return nil
	}
	dir := ws.p.Pin
	if dir == "" {
		return fmt.Errorf("workspace %s has no folder", workspaceName)
	}
	_, err = h.addSession(ws, model.Coordinator, model.RoleCoordinator, model.Location{Dir: dir})
	return err
}
