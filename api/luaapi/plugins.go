package luaapi

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

//go:embed plugins.lua
var pluginRegistry string

//go:embed plugins/*.lua
var builtinPlugins embed.FS

type plugin struct {
	name string
	opts lua.LValue
}

// Plugins collects the startup list before it runs any plugin code.
type Plugins struct {
	l       *lua.LState
	dir     string
	builtin map[string]bool
	startup []plugin
	loaded  bool
	name    string
}

func NewPlugins(l *lua.LState, configDir string) (*Plugins, error) {
	return newPlugins(l, configDir, pluginRegistry)
}

func newPlugins(l *lua.LState, configDir, source string) (*Plugins, error) {
	p := &Plugins{l: l, dir: configDir, builtin: map[string]bool{}}
	fn, err := l.Load(strings.NewReader(source), "@plugins.lua")
	if err != nil {
		return nil, err
	}
	if err := l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}); err != nil {
		return nil, err
	}
	registry, ok := l.Get(-1).(*lua.LTable)
	l.Pop(1)
	if !ok {
		return nil, errors.New("plugins.lua must return a list")
	}
	for i := 1; i <= registry.Len(); i++ {
		entry, ok := registry.RawGetInt(i).(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("plugins.lua: entry %d must be a table", i)
		}
		name := lua.LVAsString(entry.RawGetString("name"))
		if !pluginName(name) || p.builtin[name] {
			return nil, fmt.Errorf("plugins.lua: invalid or duplicate plugin %q", name)
		}
		p.builtin[name] = true
		if lua.LVAsBool(entry.RawGetString("enabled")) {
			p.enable(plugin{name, lua.LNil})
		}
	}
	nh := l.GetGlobal("neoharness").(*lua.LTable)
	l.SetField(nh, "use", l.NewFunction(p.use))
	control := l.NewTable()
	l.SetField(control, "clear", l.NewFunction(p.clear))
	l.SetField(nh, "plugins", control)
	return p, nil
}

func pluginName(name string) bool {
	return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

func (p *Plugins) enable(entry plugin) {
	for i, current := range p.startup {
		if current.name == entry.name {
			p.startup[i] = entry
			return
		}
	}
	p.startup = append(p.startup, entry)
}

func (p *Plugins) use(l *lua.LState) int {
	if p.loaded {
		l.RaiseError("neoharness.use only works while loading init.lua")
		return 0
	}
	name := l.CheckString(1)
	if !pluginName(name) {
		l.ArgError(1, "expected a plugin name with lowercase letters, digits, '-' or '_'")
		return 0
	}
	opts := l.Get(2)
	if opts != lua.LNil {
		opts = l.CheckTable(2)
	}
	p.enable(plugin{name, opts})
	return 0
}

func (p *Plugins) clear(l *lua.LState) int {
	if p.loaded {
		l.RaiseError("neoharness.plugins.clear only works while loading init.lua")
		return 0
	}
	p.startup = nil
	return 0
}

// Name is the plugin currently being loaded, or empty outside startup.
func (p *Plugins) Name() string { return p.name }

// Transfer copies the startup list and its options to a separate Lua state.
func (p *Plugins) Transfer(l *lua.LState) (*Plugins, error) {
	next := &Plugins{l: l, dir: p.dir, builtin: p.builtin}
	for _, entry := range p.startup {
		raw, err := Encode(entry.opts)
		if err != nil {
			return nil, fmt.Errorf("plugin %s options: %w", entry.name, err)
		}
		var opts any
		if err := json.Unmarshal(raw, &opts); err != nil {
			return nil, err
		}
		next.startup = append(next.startup, plugin{entry.name, ToLua(l, opts)})
	}
	p.loaded = true
	return next, nil
}

func (p *Plugins) Empty() bool { return len(p.startup) == 0 }

// Load calls each startup file once. run supplies the host's Lua time limit.
func (p *Plugins) Load(run func(func() error) error) error {
	if p.loaded {
		return nil
	}
	p.loaded = true
	var errs []error
	for _, entry := range p.startup {
		p.name = entry.name
		if err := run(func() error { return p.load(entry) }); err != nil {
			errs = append(errs, fmt.Errorf("plugin %s: %w", entry.name, err))
		}
	}
	p.name = ""
	return errors.Join(errs...)
}

func (p *Plugins) load(entry plugin) error {
	path := filepath.Join(p.dir, "plugins", entry.name+".lua")
	var src []byte
	var err error
	if p.dir != "" {
		src, err = os.ReadFile(path)
	} else {
		err = os.ErrNotExist
	}
	if errors.Is(err, os.ErrNotExist) && p.builtin[entry.name] {
		path = "plugins/" + entry.name + ".lua"
		src, err = builtinPlugins.ReadFile(path)
	}
	if err != nil {
		return err
	}
	fn, err := p.l.Load(strings.NewReader(string(src)), "@"+path)
	if err != nil {
		return err
	}
	return p.l.CallByParam(lua.P{Fn: fn, Protect: true}, entry.opts)
}
