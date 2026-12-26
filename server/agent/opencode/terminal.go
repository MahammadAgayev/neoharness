package opencode

import (
	"maps"
	"strings"
)

// ACP lists these, but drops the native command feedback.
var terminalCommands = map[string]string{
	"goal":       "open OpenCode to set, pause, resume or clear a goal",
	"automation": "open OpenCode to manage scheduled work",
}

func (a *Agent) TerminalCommands() map[string]string {
	return maps.Clone(terminalCommands)
}

func (a *Agent) OpenTerminalCommand(conversation, text string) []string {
	args := append([]string(nil), a.Command...)
	if strings.HasPrefix(conversation, "ses_") {
		// Resume from disk after the native client has used the conversation.
		if c, ok := a.p.pool.Take(conversation, ""); ok {
			c.Kill()
		}
		args = append(args, "--session", conversation)
	}
	return append(args, "--prompt", text)
}
