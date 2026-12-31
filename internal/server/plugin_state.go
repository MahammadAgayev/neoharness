package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"

	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/oneline"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func (th *session) pluginState() protocol.PluginState {
	out := make(protocol.PluginState)
	for _, state := range []protocol.PluginState{th.t.SessionPlugins, th.t.ConversationPlugins, th.turnPluginState()} {
		for plugin, values := range state {
			if out[plugin] == nil {
				out[plugin] = make(map[string]json.RawMessage)
			}
			maps.Copy(out[plugin], values)
		}
	}
	return out
}

func (h *Server) PluginJournal(target protocol.PluginTarget, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return err
	}
	if target.Conversation != "" && target.Conversation != th.pluginConversation {
		return errors.New("ended")
	}
	h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalPlugin, Text: oneline.Cut(text, replyLimit)})
	h.changed(ws, th)
	return nil
}

func (th *session) turnPluginState() protocol.PluginState {
	if th.run != nil {
		return th.run.plugins
	}
	return nil
}

func (h *Server) PluginState(target protocol.PluginTarget, plugin, key string) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return nil, err
	}
	if target.Conversation != "" && target.Conversation != th.pluginConversation {
		return nil, errors.New("ended")
	}
	for _, state := range []protocol.PluginState{th.turnPluginState(), th.t.ConversationPlugins, th.t.SessionPlugins} {
		if v := state[plugin][key]; v != nil {
			return v, nil
		}
	}
	return nil, nil
}

func (h *Server) SetPluginState(target protocol.PluginTarget, plugin, key, life string, value json.RawMessage) error {
	if plugin == "" || key == "" || len(key) > 128 || len(value) > 64<<10 || value != nil && !json.Valid(value) {
		return errors.New("invalid plugin state")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return err
	}
	var state *protocol.PluginState
	switch life {
	case "turn":
		if th.run == nil || th.run.id != target.Turn || th.run.ctx.Err() != nil {
			return errors.New("ended")
		}
		state = &th.run.plugins
	case "", "conversation":
		if target.Conversation != "" && target.Conversation != th.pluginConversation {
			return errors.New("ended")
		}
		state = &th.t.ConversationPlugins
	case "session":
		state = &th.t.SessionPlugins
	default:
		return errors.New("unknown plugin state lifetime")
	}
	next := maps.Clone(*state)
	if next == nil {
		next = make(protocol.PluginState)
	}
	values := maps.Clone(next[plugin])
	if values == nil {
		values = make(map[string]json.RawMessage)
	}
	if value == nil {
		delete(values, key)
	} else {
		values[key] = value
	}
	if len(values) == 0 {
		delete(next, plugin)
	} else {
		next[plugin] = values
	}
	previous := *state
	*state = next
	if life != "turn" {
		if err := store.SaveSessionSnapshot(ws.p.Name, th.t); err != nil {
			*state = previous
			return err
		}
	}
	v := h.view(ws, th)
	h.publish(protocol.Update{Kind: protocol.UpdateSession, Workspace: target.Project, Session: target.Session, View: &v})
	return nil
}

func (h *Server) pluginEvent(ws *space, th *session, name string, data map[string]any) {
	target := pluginTarget(ws, th)
	h.publish(protocol.Update{Kind: protocol.UpdatePluginEvent, Workspace: target.Project, Session: target.Session,
		PluginEvent: &protocol.PluginEvent{PluginTarget: target, Name: name, Data: data}})
}

func (h *Server) PluginContext(target protocol.PluginTarget) protocol.PluginTarget {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return target
	}
	return pluginTarget(ws, th)
}

func (h *Server) PluginTurnContext(target protocol.PluginTarget) context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(target.Project, target.Session)
	if err != nil || th.run == nil || th.run.id != target.Turn {
		return nil
	}
	return th.run.ctx
}

func pluginTarget(ws *space, th *session) protocol.PluginTarget {
	if th.pluginConversation == "" {
		th.pluginConversation = store.NewID()
	}
	target := protocol.PluginTarget{Project: ws.p.Name, Session: th.t.Name, Conversation: th.pluginConversation}
	if th.run != nil && th.run.clock != nil {
		target.Turn = th.run.id
	}
	return target
}

// SetPluginUI keeps what the loaded plugins add to a TUI, and tells every TUI.
func (h *Server) SetPluginUI(ui protocol.PluginUI) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pluginUI = ui
	h.publish(protocol.Update{Kind: protocol.UpdatePlugins, Plugins: &ui})
}

func (h *Server) PluginUI() protocol.PluginUI {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pluginUI
}

// SetWidgets keeps a session's rendered widgets. The update is not a session
// update, as those render the widgets again.
func (h *Server) SetWidgets(project, session string, widgets []protocol.Widget) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(project, session)
	if err != nil || reflect.DeepEqual(th.widgets, widgets) {
		return
	}
	th.widgets = widgets
	h.publish(protocol.Update{Kind: protocol.UpdateWidgets, Workspace: project, Session: session, Widgets: widgets})
}

func (h *Server) PluginNotice(project, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publish(protocol.Update{Kind: protocol.UpdateNotice, Workspace: project, Text: text})
}
