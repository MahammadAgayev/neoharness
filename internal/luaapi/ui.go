package luaapi

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

// goneSettings are the server settings of older versions, which an init.lua
// may still set.
var goneSettings = []string{"attention", "focus_edit", "mcp_port", "notify", "remote_command", "todos", "progress"}

type bindRec struct {
	protocol.PluginBind
	// keys says the target is keys, never an action: keymap.set's rhs.
	keys bool
}

// Recorder collects what defaults.lua, init.lua and the plugins add to a TUI:
// binds, colors, options and the commands to run at start. It does the same
// in the server and in a test, so a TUI only reads data.
type Recorder struct {
	// Loading is on while a config or a plugin loads; its calls do nothing
	// at any other time.
	Loading bool
	// Name is the file that loads now, and From whose binds it makes:
	// protocol.BindDefaults, protocol.BindInit, or "" for a plugin.
	Name, From string
	// Func gives a Lua function of a bind the name of an action that runs it
	// in the server; "" when v is not a function.
	Func func(v lua.LValue) string
	nh   *lua.LTable

	binds      []bindRec
	colors     map[string]map[string]any
	highlights map[string]map[string]any
	cmds       []string
	notes      []string
	gone       []string
	goneName   string
	oldName    string
}

// Attach tells the recorder the neoharness table, for the options.
func (r *Recorder) Attach(nh *lua.LTable) { r.nh = nh }

// Funcs are the functions of the neoharness table that it runs.
func (r *Recorder) Funcs() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"bind":       r.bind(false),
		"unbind":     r.bind(true),
		"keymap.set": r.keymapSet,
		"keymap.del": r.keymapDel,
		"hl":         r.hl,
	}
}

// Set sees the setup calls, to name the settings that are gone.
func (r *Recorder) Set(module, key string, v lua.LValue) {
	note := func(key string) {
		if slices.Contains(goneSettings, key) && !slices.Contains(r.gone, key) {
			r.gone = append(r.gone, key)
			r.goneName = r.Name
		}
	}
	// The keys of agents are names the person chose.
	if module != "neoharness.agents" {
		note(key)
	} else if t, ok := v.(*lua.LTable); ok {
		t.ForEach(func(k, _ lua.LValue) { note(k.String()) })
	}
}

func (r *Recorder) note(format string, args ...any) {
	r.notes = append(r.notes, fmt.Sprintf(format, args...))
}

// Cmd records an ex command to run at start.
func (r *Recorder) Cmd(line string) {
	if line = strings.TrimPrefix(strings.TrimSpace(line), ":"); line != "" {
		r.cmds = append(r.cmds, line)
	}
}

// Note records a message for the person.
func (r *Recorder) Note(text string) { r.notes = append(r.notes, text) }

// leader is neoharness.o.leader now.
func (r *Recorder) leader() string {
	if o, ok := r.nh.RawGetString("o").(*lua.LTable); ok {
		if s, ok := o.RawGetString("leader").(lua.LString); ok && s != "" {
			return string(s)
		}
	}
	return " "
}

// modeOf says which of Normal (with Visual) and Insert a map is for.
func (r *Recorder) modeOf(v lua.LValue) (normal, insert bool) {
	check := func(m string) {
		normal = normal || m == "n" || m == "v" || m == "x" || m == ""
		insert = insert || m == "i"
	}
	switch m := v.(type) {
	case lua.LString:
		check(string(m))
	case *lua.LTable:
		m.ForEach(func(_, v lua.LValue) { check(v.String()) })
	}
	if !normal && !insert {
		r.note("%s: only Normal, Visual and Insert maps work, not %q", r.Name, v.String())
	}
	return normal, insert
}

// add makes the bind for each mode it is for.
func (r *Recorder) add(b bindRec, normal, insert bool) {
	b.From = r.From
	if r.From == protocol.BindInit {
		b.Leader = r.leader()
	}
	for _, in := range []bool{false, true} {
		if in && !insert || !in && !normal {
			continue
		}
		b.Insert = in
		r.binds = append(r.binds, b)
	}
}

func (r *Recorder) keymapSet(l *lua.LState) int {
	if !r.Loading {
		return 0
	}
	if r.From != protocol.BindDefaults {
		r.oldName = r.Name
	}
	normal, insert := r.modeOf(l.Get(1))
	if !normal && !insert {
		return 0
	}
	b := bindRec{PluginBind: protocol.PluginBind{Key: l.CheckString(2)}}
	if opts, ok := l.Get(4).(*lua.LTable); ok {
		b.Remap = lua.LVAsBool(l.GetField(opts, "remap"))
	}
	switch rhs := l.Get(3).(type) {
	case *lua.LFunction:
		b.Action = r.Func(rhs)
	case lua.LString:
		b.Keys, b.keys = string(rhs), true
	default:
		l.ArgError(3, "a string of keys or a function")
	}
	r.add(b, normal, insert)
	return 0
}

func (r *Recorder) keymapDel(l *lua.LState) int {
	if !r.Loading {
		return 0
	}
	if r.From != protocol.BindDefaults {
		r.oldName = r.Name
	}
	normal, insert := r.modeOf(l.Get(1))
	r.add(bindRec{PluginBind: protocol.PluginBind{Key: l.CheckString(2), Remove: true}}, normal, insert)
	return 0
}

// bind is neoharness.bind, or unbind: bind(lhs, target, opts) and
// unbind(lhs, opts), where opts holds mode ("n" when left out), args, remap
// and ft.
func (r *Recorder) bind(remove bool) lua.LGFunction {
	return func(l *lua.LState) int {
		if !r.Loading {
			return 0
		}
		n := 3
		if remove {
			n = 2
		}
		opts := l.OptTable(n, l.NewTable())
		mode := opts.RawGetString("mode")
		if mode == lua.LNil {
			mode = lua.LString("n")
		}
		normal, insert := r.modeOf(mode)
		if !normal && !insert {
			return 0
		}
		args, err := Args(opts.RawGetString("args"))
		if err != nil {
			l.RaiseError("%s", err)
		}
		b := bindRec{PluginBind: protocol.PluginBind{Key: l.CheckString(1), FT: lua.LVAsString(opts.RawGetString("ft")),
			Remove: remove, Remap: lua.LVAsBool(opts.RawGetString("remap")), Args: args}}
		if !remove {
			if b.Action = r.Func(l.Get(2)); b.Action == "" {
				switch target := l.Get(2).(type) {
				case lua.LString:
					b.Keys = string(target)
				default:
					l.ArgError(2, "an action name, keys, an ex command or a function")
				}
			}
		}
		r.add(b, normal, insert)
		return 0
	}
}

// hl is neoharness.hl: a plugin's group, or a color of the theme.
func (r *Recorder) hl(l *lua.LState) int {
	name, opts := l.CheckString(1), l.CheckTable(2)
	if !r.Loading {
		return 0
	}
	group := map[string]any{}
	opts.ForEach(func(k, v lua.LValue) { group[k.String()] = ToGo(v) })
	into := &r.colors
	if r.From == "" {
		into = &r.highlights
	}
	if *into == nil {
		*into = map[string]map[string]any{}
	}
	(*into)[name] = group
	return 0
}

// Apply adds what was recorded to ui. A bind's target is an action when
// isAction knows its name or it has a dot, as in init.lua; else it is keys.
func (r *Recorder) Apply(ui *protocol.PluginUI, isAction func(name string) bool) {
	ui.Binds = nil
	for _, b := range r.binds {
		if !b.keys && (isAction(b.Keys) || strings.Contains(b.Keys, ".") && !strings.ContainsAny(b.Keys, "<: ")) {
			b.Action, b.Keys = b.Keys, ""
		}
		ui.Binds = append(ui.Binds, b.PluginBind)
	}
	if len(r.colors) > 0 {
		ui.Colors = maps.Clone(r.colors)
	}
	if len(r.highlights) > 0 {
		ui.Highlights = maps.Clone(r.highlights)
	}
	ui.Cmds = slices.Clone(r.cmds)
	ui.Notes = slices.Clone(r.notes)
	if r.oldName != "" {
		ui.Notes = append(ui.Notes, r.oldName+": neoharness.keymap.set is now neoharness.bind; it still works for now")
	}
	if len(r.gone) > 0 {
		gone := slices.Sorted(slices.Values(r.gone))
		ui.Notes = append(ui.Notes, fmt.Sprintf("%s: neoharness no longer has %s; delete it there", r.goneName, strings.Join(gone, ", ")))
	}
	if o, ok := r.nh.RawGetString("o").(*lua.LTable); ok {
		ui.Options = map[string]any{}
		o.ForEach(func(k, v lua.LValue) {
			if x := ToGo(v); x != nil {
				ui.Options[k.String()] = x
			}
		})
	}
}

// ReadUI runs defaults.lua, then each source, and returns what they add to a
// TUI. A bind to a function is the action "init.bind.N" here, which nothing
// runs. For tests and tools; the server does the same while it runs init.lua.
func ReadUI(name, src string) protocol.PluginUI {
	var ui protocol.PluginUI
	L := lua.NewState()
	defer L.Close()
	rec := &Recorder{Loading: true}
	n := 0
	rec.Func = func(v lua.LValue) string {
		if _, ok := v.(*lua.LFunction); !ok {
			return ""
		}
		n++
		return fmt.Sprintf("init.bind.%d", n)
	}
	actions := map[string]bool{}
	run := rec.Funcs()
	run["action"] = func(l *lua.LState) int {
		actions[lua.LVAsString(l.CheckTable(1).RawGetString("name"))] = true
		return 0
	}
	run["cmd"] = func(l *lua.LState) int { rec.Cmd(l.CheckString(1)); return 0 }
	run["notify"] = func(l *lua.LState) int { rec.Note(l.CheckString(1)); return 0 }
	run["ui.notify"] = run["notify"]
	rec.Attach(Table(L, run, func(string) lua.LGFunction { return Noop }, rec.Set))
	var errs []string
	for _, s := range [][2]string{{"defaults.lua", Defaults}, {name, src}} {
		rec.Name, rec.From = s[0], protocol.BindInit
		if s[0] == "defaults.lua" {
			rec.From = protocol.BindDefaults
		}
		if err := L.DoString(s[1]); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", s[0], err))
		}
	}
	rec.Apply(&ui, func(name string) bool { return actions[name] })
	ui.Error = strings.Join(errs, "\n")
	return ui
}
