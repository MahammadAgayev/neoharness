// Package prompts holds what the server says to its sessions.
package prompts

import (
	_ "embed"
	"strconv"
	"strings"
)

//go:embed session.md
var sessionMD string

//go:embed compact.md
var compactMD string

// SessionInput is what a server session's system prompt depends on.
type SessionInput struct {
	Workspace string
	Name      string
	Location  string
}

// Session is the system prompt for a session.
func Session(in SessionInput) string {
	return strings.NewReplacer(
		"{{workspace}}", in.Workspace,
		"{{name}}", in.Name,
		"{{location}}", in.Location,
	).Replace(sessionMD)
}

// Wake is the message a session gets when the wake-up it asked for comes.
func Wake(note string) string {
	if note = strings.TrimSpace(note); note == "" {
		return "You asked to be woken now."
	}
	return "You asked to be woken now: " + note
}

// Compact asks a session for the summary a new session starts from, as
// /compact. focus is what the person typed after /compact.
func Compact(focus string) string {
	if focus = strings.TrimSpace(focus); focus != "" {
		focus = "\nFocus on: " + focus + "\n"
	}
	return strings.Replace(compactMD, "{{focus}}", focus, 1)
}

// Compacted starts the first message of the session after /compact.
func Compacted(summary string) string {
	return "This conversation continues an earlier session that was compacted. Its summary:\n\n" + summary
}

// Shell is a command the user ran with `!` and its output, for the next
// message. bash-input and bash-stdout are the tags of Claude Code's own
// shell mode.
func Shell(command, out string, exit int) string {
	s := "<bash-input>" + command + "</bash-input>\n<bash-stdout>" + out + "</bash-stdout>"
	if exit != 0 {
		s += "\n<bash-exit-code>" + strconv.Itoa(exit) + "</bash-exit-code>"
	}
	return s
}

// TakenBack tells a session that the person took back a message it began
// to work on.
func TakenBack(text string) string {
	return "The person stopped your turn and took back this message; do not act on it:\n> " + strings.ReplaceAll(text, "\n", "\n> ")
}
