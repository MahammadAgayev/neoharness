// Package buffers holds the buffers that are part of neoharness, in Go. One is
// data in, lines out: the server offers it as an action, and a TUI draws it as
// it draws a plugin's ui.buffer, with no code for what it is about.
package buffers

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Buffer is a read-only buffer that an ex command opens.
type Buffer struct {
	// Name is its action, Command its ex command, of one word or two.
	Name, Command, Title string
	// Draw makes its lines for the project it opens from.
	Draw func(src Source, project string, now time.Time) (protocol.UIBuffer, error)
}

// Source is what the buffers read; the server is one.
type Source interface {
	Workspaces() []protocol.WorkspaceView
	Sessions(workspace string) ([]protocol.SessionView, error)
}

// All are the buffers. The server offers each of them.
var All = []Buffer{
	{Name: "sessions.all", Command: "sessions all", Title: "every project and its sessions", Draw: projects},
}

// Ago is a time in one unit, at most three columns.
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// ShortDir is a folder with ~ for the home folder.
func ShortDir(dir, home string) string {
	if home != "" && (dir == home || strings.HasPrefix(dir, home+string(os.PathSeparator))) {
		return "~" + dir[len(home):]
	}
	return dir
}
