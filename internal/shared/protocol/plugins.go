package protocol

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

const (
	// UpdatePluginEvent goes to the script engine, not to clients.
	UpdatePluginEvent UpdateKind = "plugin.event"
	// UpdatePlugins says the server loaded Lua again; Plugins is the new set.
	UpdatePlugins UpdateKind = "plugins"
	// UpdateWidgets is every plugin widget of a session, after one changed.
	UpdateWidgets UpdateKind = "widgets"
	// UpdateNotice is Text from a plugin or the server for the people
	// in a workspace.
	UpdateNotice UpdateKind = "notice"
)

// PluginUI is what the loaded plugins add to every TUI.
type PluginUI struct {
	// Commands are ex commands, of one word or two, and the action
	// each runs; Views are ex
	// commands that open a widget as a buffer, and its title.
	Commands   map[string]string         `json:"commands,omitempty"`
	Views      map[string]string         `json:"views,omitempty"`
	Binds      []PluginBind              `json:"binds,omitempty"`
	Highlights map[string]map[string]any `json:"highlights,omitempty"`
	// Colors are the hl calls of defaults.lua and init.lua; a TUI sets its
	// theme with them. Highlights are the plugins' own groups.
	Colors map[string]map[string]any `json:"colors,omitempty"`
	// Options is neoharness.o: leader, equalalways, compactwarn, chat_layout
	// and prompt_marker.
	Options map[string]any `json:"options,omitempty"`
	// Cmds are the ex commands init.lua gave while it loaded; a TUI runs them
	// once the binds are in place.
	Cmds []string `json:"cmds,omitempty"`
	// Notes are messages about the config that are not errors: old names, and
	// maps that cannot work.
	Notes []string `json:"notes,omitempty"`
	// Renderers are the Lua sources that draw a file in the TUI, by file
	// type, as api/render runs them.
	Renderers map[string]string `json:"renderers,omitempty"`
	// Back says a plugin wants to know when the person comes back.
	Back bool `json:"back,omitempty"`
	// Error is why part of the config did not load.
	Error string `json:"error,omitempty"`
}

// The files a bind comes from; a plugin's has none. A TUI puts the binds of
// defaults.lua under the others, and a plugin's under init.lua's.
const (
	BindDefaults = "defaults"
	BindInit     = "init"
)

// PluginBind is a key that runs Action, or types Keys when Action is empty.
// Leader is neoharness.o.leader when init.lua made the bind, as Neovim takes
// it then; the binds of defaults.lua take the final one.
type PluginBind struct {
	Key    string         `json:"key"`
	From   string         `json:"from,omitempty"`
	Leader string         `json:"leader,omitempty"`
	Action string         `json:"action,omitempty"`
	Keys   string         `json:"keys,omitempty"`
	FT     string         `json:"ft,omitempty"`
	Insert bool           `json:"insert,omitempty"`
	Remove bool           `json:"remove,omitempty"`
	Remap  bool           `json:"remap,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
}

// Widget is what one plugin widget shows for a session. The server renders
// it; a TUI wraps, clips and draws it.
type Widget struct {
	ID     string `json:"id"`
	Plugin string `json:"plugin"`
	// Place is above_prompt, session_row, statusline, or view: and a command.
	Place string `json:"place"`
	// Rows are the widget's rows. A status line has one, and Right.
	Rows  [][]WidgetSpan `json:"rows,omitempty"`
	Right []WidgetSpan   `json:"right,omitempty"`
	// Fold shows only the first row until the person opens it.
	Fold bool `json:"fold,omitempty"`
	// Open and Close are the actions of on_open and on_close.
	Open  string `json:"open,omitempty"`
	Close string `json:"close,omitempty"`
}

// WidgetSpan is text in one highlight group; HLNC is the group in a pane
// without focus.
type WidgetSpan struct {
	Text string `json:"text,omitempty"`
	HL   string `json:"hl,omitempty"`
	HLNC string `json:"hlNC,omitempty"`
	// Field is a value the TUI knows as it draws: glyph, state, elapsed or
	// wake. It takes the place of %s in Text; an empty one drops the span.
	Field string `json:"field,omitempty"`
	Bold  bool   `json:"bold,omitempty"`
	// Rank says which spans on the right go first in a narrow pane.
	Rank int `json:"rank,omitempty"`
}

// UIReply answers an action a TUI called: what to do there, and then the
// result or a prompt to answer.
type UIReply struct {
	Effects []UIEffect `json:"effects,omitempty"`
	Prompt  *UIPrompt  `json:"prompt,omitempty"`
	Result  any        `json:"result,omitempty"`
}

// UIEffect is one of: a notice, an ex command, a buffer, or a ui action.
type UIEffect struct {
	Notice string         `json:"notice,omitempty"`
	Cmd    string         `json:"cmd,omitempty"`
	Buffer *UIBuffer      `json:"buffer,omitempty"`
	Action string         `json:"action,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
}

// UIBuffer is a read-only buffer of a plugin, as it was when it opened. One of
// the same Name takes its place; Title is what its status line says.
type UIBuffer struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	Lines []UILine `json:"lines"`
}

// UILine is a line of a UIBuffer. State is what a span with the field glyph
// shows, and Enter what <CR> on the line does.
type UILine struct {
	Spans []WidgetSpan `json:"spans,omitempty"`
	State State        `json:"state,omitempty"`
	Enter *UIEffect    `json:"enter,omitempty"`
}

// UIOptionNames are the Lua options a running TUI can change.
var UIOptionNames = []string{"leader", "equalalways", "compactwarn", "chat_layout", "prompt_marker"}

// UIPrompt is ui.pick, or ui.input when Input is set. Token names it in the
// answer.
type UIPrompt struct {
	Token string     `json:"token"`
	Title string     `json:"title"`
	Input bool       `json:"input,omitempty"`
	Value string     `json:"value,omitempty"`
	Items []UIChoice `json:"items,omitempty"`
}

type UIChoice struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

type PluginTool struct {
	Name, Description string
	Schema            json.RawMessage
}
