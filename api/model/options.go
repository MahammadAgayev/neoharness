package model

import (
	"fmt"
	"strconv"
	"strings"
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
	// Max bounds a number option, from 0; -1 is no bound. Hints are values
	// to complete.
	Max   int
	Hints []string
}

// LocalOptions are the :setlocal options, in the order :setlocal shows them.
var LocalOptions = []LocalOption{
	{Name: "sessions", Help: "the agent the sessions run", Agent: true},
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
	case "sessions":
		return v.SessionsAgent, true
	case "auto_compact":
		return strconv.Itoa(v.AutoCompact), true
	case "textwidth":
		return strconv.Itoa(v.TextWidth), true
	}
	return "", false
}
