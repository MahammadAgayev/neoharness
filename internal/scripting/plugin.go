package scripting

import (
	"encoding/json"
	"errors"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Target is what a plugin means with a project and a session: those it names,
// or else where it runs. Another project or session has no turn.
func Target(at protocol.PluginTarget, project, session string) protocol.PluginTarget {
	if project != "" && project != at.Project {
		at = protocol.PluginTarget{Project: project, Session: at.Session}
	}
	if session != "" && session != at.Session {
		at = protocol.PluginTarget{Project: at.Project, Session: session}
	}
	return at
}

// Journal writes a line to the journal of a project.
func (a *API) Journal(at protocol.PluginTarget, text string) error {
	if text == "" {
		return errors.New("journal needs text")
	}
	return a.h.PluginJournal(at, text)
}

// State is what a plugin kept under a key, nil when there is nothing.
func (a *API) State(at protocol.PluginTarget, plugin, key string) (value any, err error) {
	raw, err := a.h.PluginState(at, plugin, key)
	if err != nil || raw == nil {
		return nil, err
	}
	err = json.Unmarshal(raw, &value)
	return value, err
}

// SetState keeps a value under a key; nil removes it. life says when it goes.
func (a *API) SetState(at protocol.PluginTarget, plugin, key, life string, value json.RawMessage) error {
	return a.h.SetPluginState(at, plugin, key, life, value)
}

// Notice says text in every TUI of a project.
func (a *API) Notice(project, text string) { a.h.PluginNotice(project, text) }
