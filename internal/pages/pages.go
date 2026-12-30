// Package pages holds the pages that are part of neoharness, in Go. A page is
// data in, rows out: the server offers it as an action, and a TUI draws it as
// it draws a plugin's ui.page, with no code for what it is about.
package pages

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Page is a page that an ex command opens.
type Page struct {
	// Name is its action, Command its ex command, of one word or two.
	Name, Command, Title string
	// Draw makes the page for the project it opens from.
	Draw func(src Source, project string, now time.Time) (protocol.UIPage, error)
}

// Source is what the pages read; the server is one.
type Source interface {
	Workspaces() []protocol.WorkspaceView
	Sessions(workspace string) ([]protocol.SessionView, error)
}

// All are the pages. The server offers each of them.
var All = []Page{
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
