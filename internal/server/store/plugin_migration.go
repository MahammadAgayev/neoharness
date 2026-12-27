package store

import (
	"encoding/json"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
)

// Old session files held these values before plugins owned their state.
func readSessionFile(path string) (*entities.Session, error) {
	var old struct {
		entities.Session
		Todos json.RawMessage `json:"todos"`
		Recap string          `json:"recap"`
	}
	if err := readJSON(path, &old); err != nil {
		return nil, err
	}
	t := &old.Session
	keep := func(state *protocol.PluginState, plugin, key string, value any) {
		if (*state)[plugin][key] != nil {
			return
		}
		if *state == nil {
			*state = make(protocol.PluginState)
		}
		if (*state)[plugin] == nil {
			(*state)[plugin] = make(map[string]json.RawMessage)
		}
		raw, _ := json.Marshal(value)
		(*state)[plugin][key] = raw
	}
	if len(old.Todos) > 0 && old.Todos[0] == '[' {
		keep(&t.ConversationPlugins, "todo", "list", old.Todos)
	}
	if old.Recap != "" {
		keep(&t.SessionPlugins, "recap", "text", old.Recap)
	}
	return t, nil
}
