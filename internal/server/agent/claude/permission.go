package claude

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

// HarnessTool reports whether a tool Claude asks about is one of the
// neoharness tools. They only reach the server, and a session that had to ask
// before reporting progress would wait on the person for nothing.
func HarnessTool(name string) bool { return strings.HasPrefix(name, harnessTools) }

// Prompt is Claude Code's permission prompt tool: it calls the harness's
// permission_prompt with --permission-prompt-tool.
type Prompt struct{}

// Ask is the card for Claude's call to tool; the harness's own tools need
// none.
func (Prompt) Ask(tool string, input json.RawMessage, dir string) (agent.Permission, bool) {
	if HarnessTool(tool) {
		return agent.Permission{}, false
	}
	return Ask(tool, input, dir), true
}

// Reply is the JSON Claude Code expects back from a permission prompt tool.
// An allow must echo the input, which Claude then uses as the tool's actual
// input.
func (Prompt) Reply(allow bool, msg string, input json.RawMessage) string {
	var reply map[string]any
	if allow {
		var in any = map[string]any{}
		if len(input) > 0 {
			_ = json.Unmarshal(input, &in)
		}
		if in == nil {
			in = map[string]any{}
		}
		reply = map[string]any{"behavior": "allow", "updatedInput": in}
	} else {
		if msg == "" {
			msg = "The person denied this."
		}
		reply = map[string]any{"behavior": "deny", "message": msg}
	}
	data, _ := json.Marshal(reply)
	return string(data)
}

// Ask turns Claude's permission prompt for a tool call into the server's terms.
// dir is the session's folder: an "always" for a file edit covers only that
// folder.
func Ask(tool string, input json.RawMessage, dir string) agent.Permission {
	return agent.Permission{Tool: tool, Detail: inputDetail(input), Scope: scope(tool, input, dir)}
}

// inputDetail picks the part of a tool's input worth showing in a permission
// prompt.
func inputDetail(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "url", "pattern"} {
		if s, ok := m[k].(string); ok && s != "" {
			return strings.Join(strings.Fields(s), " ")
		}
	}
	for _, v := range m {
		if s, ok := v.(string); ok && s != "" {
			return strings.Join(strings.Fields(s), " ")
		}
	}
	return ""
}

// scope is what an "allow always" remembers, and the card shows: a Bash
// command and its subcommand, the folder of a file edit, the domain of a
// fetch, else the whole tool. Empty when no rule should cover the call.
func scope(tool string, input json.RawMessage, dir string) string {
	var m struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		URL          string `json:"url"`
	}
	_ = json.Unmarshal(input, &m)
	switch tool {
	case "Bash":
		return agent.CommandScope(m.Command)
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return agent.FolderScope(m.FilePath+m.NotebookPath, dir)
	case "WebFetch":
		u, err := url.Parse(m.URL)
		if err != nil {
			return ""
		}
		return u.Hostname()
	}
	return tool
}
