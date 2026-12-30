// Package entities owns workspace and session state and its rules.
package entities

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Workspace is a workspace: a name and an optional local folder it is pinned to.
type Workspace struct {
	// Name is its ID, with a number when another folder has the same one.
	Name      string    `json:"name"`
	Pin       string    `json:"pin,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Agent is the agent :setlocal chose here; empty runs the config's.
	Agent string `json:"agent,omitempty"`
	// AutoCompact is the :setlocal auto_compact here, a percent; empty is
	// the config's.
	AutoCompact string `json:"autoCompact,omitempty"`
	// TextWidth is the :setlocal textwidth here; empty is the config's.
	TextWidth string `json:"textWidth,omitempty"`
}

var notID = regexp.MustCompile(`[^A-Za-z0-9]`)

// ID is the folder's path as a file name, by the rule of Claude Code's
// ~/.claude/projects: /src/my.api is -src-my-api. It is cut to leave room for
// a number in the 255 bytes of a file name.
func (w Workspace) ID() string {
	id := notID.ReplaceAllString(w.Pin, "-")
	return id[:min(len(id), 200)]
}

// Folder is the folder's own name.
func (w Workspace) Folder() string {
	if w.Pin == "" {
		return w.Name
	}
	return filepath.Base(w.Pin)
}

// Label is what a person sees: Folder, with as many parents as tell it from
// the others in all.
func (w Workspace) Label(all []Workspace) string {
	label := w.Folder()
	for dir := filepath.Dir(w.Pin); ; dir = filepath.Dir(dir) {
		shared := func(o Workspace) bool {
			return o.Name != w.Name && strings.HasSuffix(filepath.ToSlash(o.Pin), "/"+label)
		}
		if !slices.ContainsFunc(all, shared) {
			return label
		}
		if dir == filepath.Dir(dir) {
			return w.Name
		}
		label = filepath.Base(dir) + "/" + label
	}
}
