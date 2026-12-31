package scripting

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// MaxBufferLines is the most a buffer has: a TUI holds and styles all of it.
const MaxBufferLines = 2000

// ValidCommand says that a plugin can use name for a command or a buffer.
func ValidCommand(name string) bool {
	return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}

// OpenBuffer shows read-only lines in the window of a TUI.
func OpenBuffer(buf protocol.UIBuffer) (protocol.UIEffect, error) {
	if !ValidCommand(buf.Name) || buf.Lines == nil {
		return protocol.UIEffect{}, errors.New("ui.buffer needs a file, or a name and lines")
	}
	buf.Lines = buf.Lines[:min(MaxBufferLines, len(buf.Lines))]
	return protocol.UIEffect{Buffer: &buf}, nil
}

// OpenFile opens a file in the editor of a TUI, at a line if there is one.
func OpenFile(path string, line *float64) protocol.UIEffect {
	args := map[string]any{"path": path}
	if line != nil {
		args["line"] = *line
	}
	return protocol.UIEffect{Action: "ui.open", Args: args}
}

// UIAction runs one of the TUI's own actions.
func UIAction(name string, args map[string]any) (protocol.UIEffect, error) {
	if !slices.ContainsFunc(protocol.UIActions, func(a protocol.Action) bool { return a.Name == name }) {
		return protocol.UIEffect{}, fmt.Errorf("no UI action %q", name)
	}
	return protocol.UIEffect{Action: name, Args: args}, nil
}

// SpanText is text that a terminal can show in one row.
func SpanText(text string) string {
	text = strings.ToValidUTF8(text[:min(2048, len(text))], "")
	return strings.Map(func(r rune) rune {
		if r < 32 || r >= 127 && r < 160 {
			return ' '
		}
		return r
	}, text)
}
