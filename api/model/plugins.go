package model

import "encoding/json"

type PluginState map[string]map[string]json.RawMessage

type PluginTarget struct {
	Project      string `json:"project"`
	Session      string `json:"session"`
	Conversation string `json:"conversation,omitempty"`
	Turn         string `json:"turn,omitempty"`
}

type PluginEvent struct {
	PluginTarget
	Name string         `json:"name"`
	Data map[string]any `json:"data,omitempty"`
}

const UpdatePluginEvent UpdateKind = "plugin.event"

type PluginTool struct {
	Name, Description string
	Schema            json.RawMessage
	Roles             []Role
}
