package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// ServerSettings are the settings of the Lua config that the server needs before
// the TUI starts: require("neoharness").setup and
// require("neoharness.agents").setup.
type ServerSettings struct {
	// Coordinator names the entry of Agents that coordinators run, and
	// Sessions the one sessions run; empty runs the coordinator's.
	Coordinator, Sessions string
	Agents                map[string]AgentSettings
	// ReopenCompact is what a session the coordinator reopens does when its
	// context is past CompactWarn percent, neoharness.o.compactwarn: compact,
	// ask or off.
	ReopenCompact string
	CompactWarn   int
	// AutoCompact is the context percent at which a session compacts before
	// its next turn; 0 never.
	AutoCompact int
	// NoTodos is todos = false: sessions keep no todo list.
	NoTodos bool
	// TextWidth is the widest column of reading text; 0 is the full width.
	TextWidth int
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
}

// setupModules gives a Lua state the modules: require("neoharness") is the
// global neoharness table nh, and require("neoharness.agents") the agents'.
// require("neoharness.claude").setup(t) is agents.setup({ claude = t }), as
// it was before there were agents. Each setup call sets only the keys it
// names, so init.lua changes what defaults.lua set.
func setupModules(L *lua.LState, nh *lua.LTable, set func(module, key string, v lua.LValue)) {
	setup := func(name string) *lua.LFunction {
		return L.NewFunction(func(l *lua.LState) int {
			l.CheckTable(1).ForEach(func(k, v lua.LValue) { set(name, k.String(), v) })
			return 0
		})
	}
	L.SetField(nh, "setup", setup("neoharness"))
	L.PreloadModule("neoharness", func(l *lua.LState) int {
		l.Push(nh)
		return 1
	})
	for _, name := range []string{"neoharness.agents", "neoharness.claude"} {
		L.PreloadModule(name, func(l *lua.LState) int {
			mod := l.NewTable()
			l.SetField(mod, "setup", setup(name))
			l.Push(mod)
			return 1
		})
	}
}

// ReadServerSettings runs defaults.lua, then the init.lua at path if there is
// one, for their setup calls. Maps, colors and commands do nothing here; the
// TUI runs the same files again for those.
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
		case "context_window":
			if n, ok := v.(lua.LNumber); ok {
				a.ContextWindow = int(n)
			}
		}
		s.Agents[name] = a
	}
	nh := L.NewTable()
	setupModules(L, nh, func(module, key string, v lua.LValue) {
		switch module {
		case "neoharness.claude":
			agentKey("claude", key, v)
		case "neoharness.agents":
			if t, ok := v.(*lua.LTable); ok {
				t.ForEach(func(k, v lua.LValue) { agentKey(key, k.String(), v) })
			}
		}
		switch module + "." + key {
		case "neoharness.coordinator":
			s.Coordinator = text(v)
		// sessions is its older name.
		case "neoharness.sessions", "neoharness.threads":
			s.Sessions = text(v)
		case "neoharness.reopen_compact":
			s.ReopenCompact = text(v)
		case "neoharness.textwidth":
			if n, ok := v.(lua.LNumber); ok {
				s.TextWidth = int(n)
			}
		case "neoharness.todos":
			s.NoTodos = v == lua.LFalse
		case "neoharness.auto_compact":
			if n, ok := v.(lua.LNumber); ok {
				s.AutoCompact = int(n)
			}
		}
	})
	noop := L.NewFunction(func(*lua.LState) int { return 0 })
	keymap := L.NewTable()
	L.SetField(keymap, "set", noop)
	L.SetField(keymap, "del", noop)
	L.SetField(nh, "keymap", keymap)
	o := L.NewTable()
	L.SetField(nh, "o", o)
	// Only the setup calls count here; the server's scripts and the TUI run
	// the rest.
	for _, k := range []string{"hl", "cmd", "bind", "unbind", "action", "call", "on", "system", "defer", "notify"} {
		L.SetField(nh, k, noop)
	}
	ui := L.NewTable()
	L.SetField(ui, "select", noop)
	L.SetField(ui, "notify", noop)
	L.SetField(nh, "ui", ui)
	js := L.NewTable()
	L.SetField(js, "encode", noop)
	L.SetField(js, "decode", noop)
	L.SetField(nh, "json", js)
	L.SetGlobal("neoharness", nh)

	if err := L.DoString(defaultsLua); err != nil {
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
	if n, ok := L.GetField(o, "compactwarn").(lua.LNumber); ok {
		s.CompactWarn = int(n)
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

// Check says what is wrong with the agents the roles name.
func (s ServerSettings) Check() error {
	names := []string{s.Coordinator}
	if s.Sessions != "" {
		names = append(names, s.Sessions)
	}
	for _, n := range names {
		if _, ok := s.Agents[n]; !ok {
			return fmt.Errorf("agent %q is not in require(\"neoharness.agents\").setup", n)
		}
	}
	switch s.ReopenCompact {
	case "", "compact", "ask", "off":
	default:
		return fmt.Errorf("reopen_compact is compact, ask or off, not %q", s.ReopenCompact)
	}
	if s.TextWidth < 0 {
		return fmt.Errorf("textwidth is a column count, 0 for the full width, not %d", s.TextWidth)
	}
	if s.AutoCompact < 0 || s.AutoCompact > 100 {
		return fmt.Errorf("auto_compact is a context percent, 0 to 100, not %d", s.AutoCompact)
	}
	return nil
}
