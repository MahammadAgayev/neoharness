package claude

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/MahammadAgayev/neoharness/server/agent"
)

// HarnessTool reports whether a tool Claude asks about is one of the
// neoharness tools. They only reach the server, and a session that had to ask
// before reporting progress would wait on the person for nothing.
func HarnessTool(name string) bool { return strings.HasPrefix(name, harnessTools) }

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
