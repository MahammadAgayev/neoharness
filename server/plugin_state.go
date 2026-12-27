package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

func (th *session) pluginState() model.PluginState {
	out := make(model.PluginState)
	for _, state := range []model.PluginState{th.t.SessionPlugins, th.t.ConversationPlugins, th.turnPluginState()} {
		for plugin, values := range state {
			if out[plugin] == nil {
				out[plugin] = make(map[string]json.RawMessage)
			}
			maps.Copy(out[plugin], values)
		}
	}
	return out
}

func (h *Server) SetPluginBoard(target model.PluginTarget, plugin, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(target.Project, target.Session)
	if err != nil || target.Conversation != "" && target.Conversation != th.pluginConversation {
		return
	}
	if th.pluginBoard == nil {
		th.pluginBoard = make(map[string]string)
	}
	th.pluginBoard[plugin] = oneline.Cut(text, replyLimit)
}

func (h *Server) PluginJournal(target model.PluginTarget, text string, summary bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return err
	}
	if target.Conversation != "" && target.Conversation != th.pluginConversation {
		return errors.New("ended")
	}
	entry := model.JournalEntry{Kind: model.JournalPlugin, Text: oneline.Cut(text, replyLimit)}
	if summary {
		entry.ID = "summary"
	}
	h.note(ws, th, entry)
	h.changed(ws, th)
	return nil
}

func (th *session) turnPluginState() model.PluginState {
	if th.run != nil {
		return th.run.plugins
	}
	return nil
}

func (h *Server) PluginState(target model.PluginTarget, plugin, key string) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return nil, err
	}
	if target.Conversation != "" && target.Conversation != th.pluginConversation {
		return nil, errors.New("ended")
	}
	for _, state := range []model.PluginState{th.turnPluginState(), th.t.ConversationPlugins, th.t.SessionPlugins} {
		if v := state[plugin][key]; v != nil {
			return v, nil
		}
	}
	return nil, nil
}

func (h *Server) SetPluginState(target model.PluginTarget, plugin, key, life string, value json.RawMessage) error {
	if plugin == "" || key == "" || len(key) > 128 || len(value) > 64<<10 || value != nil && !json.Valid(value) {
		return errors.New("invalid plugin state")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return err
	}
	var state *model.PluginState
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
		next = make(model.PluginState)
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
		if err := workspace.SaveSessionSnapshot(ws.p.Name, th.t); err != nil {
			*state = previous
			return err
		}
	}
	v := h.view(ws, th)
	h.publish(model.Update{Kind: model.UpdateSession, Workspace: target.Project, Session: target.Session, View: &v})
	return nil
}

func (h *Server) pluginEvent(ws *space, th *session, name string, data map[string]any) {
	target := pluginTarget(ws, th)
	h.publish(model.Update{Kind: model.UpdatePluginEvent, Workspace: target.Project, Session: target.Session,
		PluginEvent: &model.PluginEvent{PluginTarget: target, Name: name, Data: data}})
}

func (h *Server) PluginContext(target model.PluginTarget) model.PluginTarget {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(target.Project, target.Session)
	if err != nil {
		return target
	}
	return pluginTarget(ws, th)
}

func (h *Server) PluginTurnContext(target model.PluginTarget) context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(target.Project, target.Session)
	if err != nil || th.run == nil || th.run.id != target.Turn {
		return nil
	}
	return th.run.ctx
}

func pluginTarget(ws *space, th *session) model.PluginTarget {
	if th.pluginConversation == "" {
		th.pluginConversation = workspace.NewID()
	}
	target := model.PluginTarget{Project: ws.p.Name, Session: th.t.Name, Conversation: th.pluginConversation}
	if th.run != nil && th.run.clock != nil {
		target.Turn = th.run.id
	}
	return target
}

// SetPluginUI keeps what the loaded plugins add to a TUI, and tells every TUI.
func (h *Server) SetPluginUI(ui model.PluginUI) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pluginUI = ui
	h.publish(model.Update{Kind: model.UpdatePlugins, Plugins: &ui})
}

func (h *Server) PluginUI() model.PluginUI {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pluginUI
}

// SetWidgets keeps a session's rendered widgets. The update is not a session
// update, as those render the widgets again.
func (h *Server) SetWidgets(project, session string, widgets []model.Widget) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(project, session)
	if err != nil || reflect.DeepEqual(th.widgets, widgets) {
		return
	}
	th.widgets = widgets
	h.publish(model.Update{Kind: model.UpdateWidgets, Workspace: project, Session: session, Widgets: widgets})
}

func (h *Server) PluginNotice(project, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publish(model.Update{Kind: model.UpdateNotice, Workspace: project, Text: text})
}
