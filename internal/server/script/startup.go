package script

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/render"
	"github.com/MahammadAgayev/neoharness/plugins"
	lua "github.com/yuin/gopher-lua"
)

type plugin struct {
	name string
	// core plugins load from the binary only, whatever init.lua says.
	core bool
	opts lua.LValue
}

// startup is the list of plugins that neoharness.use collects. They run
// after init.lua, so it can change what defaults.lua chose.
type startup struct {
	dir    string
	list   []plugin
	loaded bool
	// name is the plugin that loads now; empty outside startup.
	name string
	// renderers are the sources of the plugins that return a renderer, by
	// file type.
	renderers map[string]string
}

func (s *startup) use(l *lua.LState) int {
	if s.loaded {
		l.RaiseError("neoharness.use only works while loading init.lua")
	}
	name := l.CheckString(1)
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		l.ArgError(1, "expected a plugin name with lowercase letters, digits, '-' or '_'")
	}
	if l.Get(2) == lua.LFalse {
		s.list = slices.DeleteFunc(s.list, func(p plugin) bool { return p.name == name })
		return 0
	}
	entry := plugin{name: name, opts: l.Get(2)}
	if entry.opts != lua.LNil {
		entry.opts = l.CheckTable(2)
	}
	for i := range s.list {
		if s.list[i].name == name {
			s.list[i] = entry
			return 0
		}
	}
	s.list = append(s.list, entry)
	return 0
}

func (s *startup) clear(l *lua.LState) int {
	if s.loaded {
		l.RaiseError("neoharness.plugins.clear only works while loading init.lua")
	}
	s.list = nil
	return 0
}

// corePlugins are the built-in plugins that no config turns off.
func corePlugins() []plugin {
	files, _ := fs.Glob(plugins.Files, "core/*.lua")
	var out []plugin
	for _, f := range files {
		out = append(out, plugin{name: strings.TrimSuffix(path.Base(f), ".lua"), core: true, opts: lua.LNil})
	}
	return out
}

// load runs each plugin once, the core ones first. One that fails does not
// stop the others.
func (s *startup) load(l *lua.LState, run func(func() error) error) error {
	s.loaded = true
	s.renderers = map[string]string{}
	var errs []error
	for _, p := range append(corePlugins(), s.list...) {
		s.name = p.name
		if err := run(func() error { return s.loadOne(l, p) }); err != nil {
			errs = append(errs, fmt.Errorf("plugin %s: %w", p.name, err))
		}
	}
	s.name = ""
	return errors.Join(errs...)
}

func (s *startup) loadOne(l *lua.LState, p plugin) error {
	file := p.name + ".lua"
	if p.core {
		file = "core/" + file
	}
	from, src, err := file, []byte(nil), fs.ErrNotExist
	if s.dir != "" && !p.core {
		from = filepath.Join(s.dir, "plugins", file)
		src, err = os.ReadFile(from)
	}
	if errors.Is(err, fs.ErrNotExist) {
		if src, err = plugins.Files.ReadFile(file); err != nil {
			return fmt.Errorf("no %s, and no built-in plugin of that name", from)
		}
		from = "plugins/" + file
	}
	if err != nil {
		return err
	}
	fn, err := l.Load(strings.NewReader(string(src)), "@"+from)
	if err != nil {
		return err
	}
	if err := l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, p.opts); err != nil {
		return err
	}
	if ft, ok := render.Is(l.Get(-1)); ok {
		s.renderers[ft] = string(src)
	}
	l.Pop(1)
	return nil
}
