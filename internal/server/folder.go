package server

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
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
		if ws, err = h.create(h.freeName(filepath.Base(dir)), dir); err != nil {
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
		if _, err := os.Stat(store.Dir(name)); err != nil && !taken {
			return name
		}
	}
}

// label is what a person sees for a workspace: its folder's name, with as
// many parents as tell it from the others. Callers hold h.mu.
func (h *Server) label(ws *space) string {
	if ws.p.Pin == "" {
		return ws.p.Name
	}
	parts := pathParts(ws.p.Pin)
	for n := 1; n <= len(parts); n++ {
		tail := parts[len(parts)-n:]
		shared := false
		for _, w := range h.workspaces {
			other := pathParts(w.p.Pin)
			if w != ws && len(other) >= n && slices.Equal(other[len(other)-n:], tail) {
				shared = true
				break
			}
		}
		if !shared {
			return strings.Join(tail, "/")
		}
	}
	return ws.p.Name
}

func pathParts(dir string) []string {
	return strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == filepath.Separator })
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
