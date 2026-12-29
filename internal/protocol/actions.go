package protocol

// Action is a thing a key, :do, `neoharness do` or a script can run. Args
// names each argument's type: string, number or boolean, with ? when it may
// be left out. Where is "server", or "tui" for a ui.* action that runs in
// the TUI that calls it.
type Action struct {
	Name   string            `json:"name"`
	Title  string            `json:"title,omitempty"`
	Args   map[string]string `json:"args,omitempty"`
	Where  string            `json:"where"`
	Plugin string            `json:"plugin,omitempty"`
	Lua    bool              `json:"lua,omitempty"`
}

// UIActions are the built-in actions that run in the TUI that calls them.
// The server lists them; the TUI runs exactly these, and a test holds the two
// to this one list.
var UIActions = []Action{
	{Name: "ui.sessions", Title: "the sessions pane", Where: "tui"},
	{Name: "ui.sessions_all", Title: "every project and its sessions", Where: "tui"},
	{Name: "ui.pick_session", Title: "pick an open session", Where: "tui"},
	{Name: "ui.waits", Title: "what waits for you", Where: "tui"},
	{Name: "ui.grep", Title: "search every transcript", Where: "tui"},
	{Name: "ui.yank", Title: "copy the line or selection to the system clipboard", Where: "tui"},
	{Name: "ui.notify", Title: "say text on the command line", Args: map[string]string{"text": "string"}, Where: "tui"},
	{Name: "ui.diff", Title: "the changes in the folder, as :diff", Where: "tui"},
	{Name: "ui.stack", Title: "pick a branch or pull request of the stack", Where: "tui"},
	{Name: "ui.stack_next", Title: "the next branch or pull request up the stack", Where: "tui"},
	{Name: "ui.stack_prev", Title: "the one down the stack", Where: "tui"},
	{Name: "ui.stage", Title: "stage the file, hunk or lines under the cursor", Where: "tui"},
	{Name: "ui.unstage", Title: "unstage the file, hunk or lines under the cursor", Where: "tui"},
	{Name: "ui.toggle_stage", Title: "stage or unstage what is under the cursor", Where: "tui"},
	{Name: "ui.discard", Title: "discard the change under the cursor", Where: "tui"},
	{Name: "ui.toggle_diff", Title: "show or hide a file's diff", Where: "tui"},
	{Name: "ui.open_diff", Title: "show a file's diff", Where: "tui"},
	{Name: "ui.close_diff", Title: "hide a file's diff", Where: "tui"},
	{Name: "ui.comment", Title: "a review comment on the line or selection", Where: "tui"},
	{Name: "ui.toggle_widget", Title: "open or close a plugin's fold above the prompt", Args: map[string]string{"plugin": "string"}, Where: "tui"},
	{Name: "ui.commit", Title: "commit what is staged", Args: map[string]string{"amend": "boolean?"}, Where: "tui"},
}
