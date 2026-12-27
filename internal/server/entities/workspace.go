// Package entities owns workspace and session state and its rules.
package entities

import "time"

// Workspace is a workspace: a name and an optional local folder it is pinned to.
type Workspace struct {
	Name      string    `json:"name"`
	Pin       string    `json:"pin,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Deleted hides the workspace. Its data stays, so the delete can be
	// undone by hand.
	Deleted bool `json:"deleted,omitempty"`
	// Sessions is the agent :setlocal chose here; empty runs the config's.
	Sessions string `json:"sessions,omitempty"`
	// AutoCompact is the :setlocal auto_compact here, a percent; empty is
	// the config's.
	AutoCompact string `json:"autoCompact,omitempty"`
	// TextWidth is the :setlocal textwidth here; empty is the config's.
	TextWidth string `json:"textWidth,omitempty"`
}
