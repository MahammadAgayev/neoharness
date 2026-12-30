// Package entities owns workspace and session state and its rules.
package entities

import (
	"path/filepath"
	"time"
)

// Workspace is a workspace: a name and an optional local folder it is pinned to.
type Workspace struct {
	// Name is its id: the pinned path as a file name, such as -src-api.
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

// Folder is the last part of the pinned path: a short name that stays the
// same whatever other workspaces there are.
func (w Workspace) Folder() string {
	if w.Pin == "" {
		return w.Name
	}
	return filepath.Base(w.Pin)
}
