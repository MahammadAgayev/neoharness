package lua

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/lua/builtin"
	lua "github.com/yuin/gopher-lua"
)

type plugin struct {
	name string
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
	entry := plugin{name, l.Get(2)}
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

// load runs each plugin once. One that fails does not stop the others.
func (s *startup) load(l *lua.LState, run func(func() error) error) error {
	s.loaded = true
	s.renderers = map[string]string{}
	var errs []error
	for _, p := range s.list {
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
	path, src, err := file, []byte(nil), fs.ErrNotExist
	if s.dir != "" {
		path = filepath.Join(s.dir, "plugins", file)
		src, err = os.ReadFile(path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		if src, err = builtin.File(file); err != nil {
			return fmt.Errorf("no %s, and no built-in plugin of that name", path)
		}
		path = "plugins/" + file
	}
	if err != nil {
		return err
	}
	fn, err := l.Load(strings.NewReader(string(src)), "@"+path)
	if err != nil {
		return err
	}
	if err := l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, p.opts); err != nil {
		return err
	}
	if ft, ok := rendererFor(l.Get(-1)); ok {
		s.renderers[ft] = string(src)
	}
	l.Pop(1)
	return nil
}

// rendererFor is the file type a plugin's result draws, when it is a renderer:
// a table with ft and marks, which the TUI runs.
func rendererFor(v lua.LValue) (ft string, ok bool) {
	t, _ := v.(*lua.LTable)
	if t == nil {
		return "", false
	}
	name, named := t.RawGetString("ft").(lua.LString)
	_, draws := t.RawGetString("marks").(*lua.LFunction)
	return string(name), named && draws
}
