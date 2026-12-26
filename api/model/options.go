package model

import (
	"fmt"
	"strconv"
	"strings"
)

// What a resolved session with a full context does when the coordinator
// writes to it: compact first, ask the person, or neither.
const (
	ReopenCompact = "compact"
	ReopenAsk     = "ask"
	ReopenOff     = "off"
)

// LocalOption is a setting :setlocal sets for one workspace, over the
// server's setup. The server checks a value with Check, and the TUI
// completes, shows and lists the options from LocalOptions, so a new option
// is one entry here and one field to keep it in.
type LocalOption struct {
	Name string
	// Help is one line for :help and errors.
	Help string
	// Agent says the value names an agent of the config.
	Agent bool
	// Enum is every value an enum option takes.
	Enum []string
	// Max bounds a number option, from 0; -1 is no bound. Hints are values
	// to complete.
	Max   int
	Hints []string
}

// LocalOptions are the :setlocal options, in the order :setlocal shows them.
var LocalOptions = []LocalOption{
	{Name: "coordinator", Help: "the agent the coordinator runs", Agent: true},
	{Name: "sessions", Help: "the agent the sessions run", Agent: true},
	{Name: "reopen_compact", Help: "when the coordinator reopens a session past compactwarn: compact first, ask you, or off",
		Enum: []string{ReopenCompact, ReopenAsk, ReopenOff}},
	{Name: "auto_compact", Help: "past this context %, a session compacts before its next turn; 0 never", Max: 100, Hints: []string{"90", "0"}},
	{Name: "textwidth", Help: "the widest column of chats and artifacts, in characters; 0 the full width", Max: -1, Hints: []string{"0", "90"}},
}

// LocalOptionNamed is the option called name.
func LocalOptionNamed(name string) (LocalOption, error) {
	for _, o := range LocalOptions {
		if o.Name == name {
			return o, nil
		}
	}
	names := make([]string, len(LocalOptions))
	for i, o := range LocalOptions {
		names[i] = o.Name
	}
	return LocalOption{}, fmt.Errorf("no option %q; the options are %s", name, strings.Join(names, ", "))
}

// Check says whether v is a value of the option. Empty goes back to the
// setup, and an agent's name is checked against the config by the server.
func (o LocalOption) Check(v string) error {
	if v == "" || o.Agent {
		return nil
	}
	if o.Enum != nil {
		for _, e := range o.Enum {
			if v == e {
				return nil
			}
		}
		return fmt.Errorf("%s is %s, not %q", o.Name, strings.Join(o.Enum, ", "), v)
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || o.Max >= 0 && n > o.Max {
		if o.Max >= 0 {
			return fmt.Errorf("%s is a number from 0 to %d, not %q: %s", o.Name, o.Max, v, o.Help)
		}
		return fmt.Errorf("%s is a number from 0, not %q: %s", o.Name, v, o.Help)
	}
	return nil
}

// Local is the value of the option called name in this workspace, as
// :setlocal shows it.
func (v WorkspaceView) Local(name string) (string, bool) {
	switch name {
	case "coordinator":
		return v.CoordinatorAgent, true
	case "sessions":
		return v.SessionsAgent, true
	case "reopen_compact":
		return v.ReopenCompact, true
	case "auto_compact":
		return strconv.Itoa(v.AutoCompact), true
	case "textwidth":
		return strconv.Itoa(v.TextWidth), true
	}
	return "", false
}
