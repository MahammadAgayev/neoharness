package lua

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/shared/options"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	lua "github.com/yuin/gopher-lua"
)

// ServerSettings are the settings of the Lua config that the server needs before
// the TUI starts: require("neoharness").setup and
// require("neoharness.agents").setup.
type ServerSettings struct {
	// Agent names the entry of Agents that sessions run.
	Agent  string
	Agents map[string]AgentSettings
	// AutoCompact is the context percent at which a session compacts before
	// its next turn; 0 never.
	AutoCompact int
	// TextWidth is the widest column of reading text; 0 is the full width.
	TextWidth int
	// FirstSession is the name of the session a new project starts with.
	FirstSession string
}

// AgentSettings configure one agent.
type AgentSettings struct {
	// Kind is the adapter that runs it, such as "claude". Empty means the
	// agent's name.
	Kind string
	// Command is the command words; it may be a wrapper.
	Command []string
	// Model and Effort are used when a session has no /model or /effort of its
	// own. Empty leaves the agent's default.
	Model, Effort string
	// ContextWindow, when not 0, is the most of the model's window the
	// context percentage counts.
	ContextWindow int
	// Permissions is "allow" to run without asking; empty or "ask" asks, as
	// the agent's kind decides. Only opencode reads it.
	Permissions string
}

// ReadServerSettings runs defaults.lua, then the init.lua at path if there is
// one, for their setup calls. Maps, colors and commands do nothing here; the
// server's script engine runs the same files again and records those.
func ReadServerSettings(path string) (ServerSettings, error) {
	s := ServerSettings{Agents: map[string]AgentSettings{}}
	L := lua.NewState()
	defer L.Close()
	words := func(v lua.LValue) []string {
		if v == lua.LNil {
			return nil
		}
		return strings.Fields(v.String())
	}
	text := func(v lua.LValue) string {
		if v == lua.LNil {
			return ""
		}
		return strings.TrimSpace(v.String())
	}
	agentKey := func(name, key string, v lua.LValue) {
		a := s.Agents[name]
		switch key {
		case "kind":
			a.Kind = text(v)
		case "command":
			a.Command = words(v)
		case "model":
			a.Model = text(v)
		case "effort":
			a.Effort = text(v)
		case "permissions":
			a.Permissions = text(v)
		case "context_window":
			if n, ok := v.(lua.LNumber); ok {
				a.ContextWindow = int(n)
			}
		}
		s.Agents[name] = a
	}
	set := func(module, key string, v lua.LValue) {
		if module == "neoharness.agents" {
			if t, ok := v.(*lua.LTable); ok {
				t.ForEach(func(k, v lua.LValue) { agentKey(key, k.String(), v) })
			}
		}
		switch module + "." + key {
		case "neoharness.agent":
			s.Agent = text(v)
		case "neoharness.first_session":
			s.FirstSession = text(v)
		case "neoharness.textwidth":
			if n, ok := v.(lua.LNumber); ok {
				s.TextWidth = int(n)
			}
		case "neoharness.auto_compact":
			if n, ok := v.(lua.LNumber); ok {
				s.AutoCompact = int(n)
			}
		}
	}
	// Only the setup calls count here; the server's scripts and the TUI run
	// the rest.
	Table(L, nil, func(string) lua.LGFunction { return Noop }, set)

	if err := L.DoString(Defaults); err != nil {
		return ServerSettings{}, fmt.Errorf("defaults.lua: %w", err)
	}
	src, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return ServerSettings{}, err
	default:
		if err := L.DoString(string(src)); err != nil {
			return ServerSettings{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return s, nil
}

// Kind is the adapter of the named agent: its kind, or else its name.
func (s ServerSettings) Kind(name string) string {
	if k := s.Agents[name].Kind; k != "" {
		return k
	}
	return name
}

// Check says what is wrong with the settings.
func (s ServerSettings) Check() error {
	if _, ok := s.Agents[s.Agent]; !ok {
		return fmt.Errorf("agent %q is not in require(\"neoharness.agents\").setup", s.Agent)
	}
	if err := protocol.ValidName(s.FirstSession); err != nil {
		return fmt.Errorf("first_session: %w", err)
	}
	for name, v := range map[string]string{"textwidth": strconv.Itoa(s.TextWidth), "auto_compact": strconv.Itoa(s.AutoCompact)} {
		o, err := options.Named(name)
		if err != nil {
			return err
		}
		if err := o.Check(v); err != nil {
			return err
		}
	}
	return nil
}
