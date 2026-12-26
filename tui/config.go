package tui

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
	lua "github.com/yuin/gopher-lua"
)

//go:embed defaults.lua
var defaultsLua string

// DefaultsLua is defaults.lua, which the server runs too, before init.lua.
func DefaultsLua() string { return defaultsLua }

// mapOp is one neoharness.keymap.set or neoharness.keymap.del. leader is the leader when
// it was made, as Neovim takes it then; "" in defaults.lua, whose maps take
// the leader the user's init.lua sets.
type mapOp struct {
	// ft limits the map to buffers of one filetype (bufFT), as a
	// buffer-local map from a FileType autocmd does in Neovim.
	lhs, rhs, leader, ft string
	fn                   func(int)
	remap, del           bool
	insert               bool
}

// loadConfig runs the user's init.lua, if there is one, after defaults.lua.
// It takes a small part of Neovim's Lua API, so maps copy over from a Neovim
// config; defaults.lua shows all of it.
func (a *App) loadConfig(path string) {
	src, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.runConfig(string(src), path, false)
}

// runConfig runs a config's text: defaults.lua, or the user's init.lua. The
// Lua state stays, as maps may call its functions later. The maps are built
// again after each: the Go bindings, then defaults.lua's, then the user's.
func (a *App) runConfig(src, name string, defaults bool) {
	if a.lua == nil {
		a.luaAPI()
	}
	a.cfgName, a.cfgDefaults, a.cfgLoading, a.cfgCmds = name, defaults, true, nil
	if err := a.lua.DoString(src); err != nil {
		a.notify(fmt.Sprintf("%s: %v", name, err), a.th.Alert)
	}
	a.cfgLoading = false
	if a.cfgKeymap {
		a.notify(name+": neoharness.keymap.set is now neoharness.bind; it still works for now", a.th.Wait)
		a.cfgKeymap = false
	}
	if len(a.cfgGone) > 0 {
		slices.Sort(a.cfgGone)
		a.notify(fmt.Sprintf("%s: neoharness no longer has %s; delete it there", name, strings.Join(a.cfgGone, ", ")), a.th.Wait)
		a.cfgGone = nil
	}
	a.buildMaps()
	// The commands run once the maps are in place, as Neovim runs init.lua
	// before the first screen.
	for _, c := range a.cfgCmds {
		a.exec(c)
	}
}

// goneSettings are the server settings of older versions, which an init.lua may
// still set.
var goneSettings = []string{"attention", "focus_edit", "mcp_port", "notify", "remote_command"}

// luaAPI makes the neoharness table that configs see.
func (a *App) luaAPI() {
	L := lua.NewState()
	a.lua = L
	nh, o, keymap := L.NewTable(), L.NewTable(), L.NewTable()
	L.SetField(nh, "o", o)
	L.SetField(nh, "keymap", keymap)
	L.SetGlobal("neoharness", nh)
	// The server read the setup calls before the TUI started.
	gone := func(key string) {
		if slices.Contains(goneSettings, key) && !slices.Contains(a.cfgGone, key) {
			a.cfgGone = append(a.cfgGone, key)
		}
	}
	setupModules(L, nh, func(module, key string, v lua.LValue) {
		// The keys of agents are names the person chose.
		if module != "neoharness.agents" {
			gone(key)
		} else if t, ok := v.(*lua.LTable); ok {
			t.ForEach(func(k, _ lua.LValue) { gone(k.String()) })
		}
	})
	// modes says which of Normal (with Visual) and Insert a map is for.
	modeOf := func(v lua.LValue) (normal, insert bool) {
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
			a.notify(fmt.Sprintf("%s: only Normal, Visual and Insert maps work, not %q", a.cfgName, v.String()), a.th.Wait)
		}
		return normal, insert
	}
	modes := func(l *lua.LState) (normal, insert bool) {
		if !a.cfgDefaults {
			a.cfgKeymap = true
		}
		return modeOf(l.Get(1))
	}
	add := func(op mapOp, normal, insert bool) {
		if !a.cfgDefaults {
			op.leader = a.leader()
		}
		for _, in := range []bool{false, true} {
			if in && !insert || !in && !normal {
				continue
			}
			op.insert = in
			if a.cfgDefaults {
				a.defaultMaps = append(a.defaultMaps, op)
			} else {
				a.userMaps = append(a.userMaps, op)
			}
		}
	}
	L.SetField(keymap, "set", L.NewFunction(func(l *lua.LState) int {
		normal, insert := modes(l)
		if !normal && !insert {
			return 0
		}
		op := mapOp{lhs: l.CheckString(2)}
		if opts, ok := l.Get(4).(*lua.LTable); ok {
			op.remap = lua.LVAsBool(l.GetField(opts, "remap"))
		}
		switch rhs := l.Get(3).(type) {
		case *lua.LFunction:
			op.fn = func(int) {
				if err := L.CallByParam(lua.P{Fn: rhs, NRet: 0, Protect: true}); err != nil {
					a.notify(err.Error(), a.th.Alert)
				}
			}
		case lua.LString:
			op.rhs = string(rhs)
		default:
			l.ArgError(3, "a string of keys or a function")
		}
		add(op, normal, insert)
		return 0
	}))
	L.SetField(keymap, "del", L.NewFunction(func(l *lua.LState) int {
		normal, insert := modes(l)
		add(mapOp{lhs: l.CheckString(2), del: true}, normal, insert)
		return 0
	}))
	// bindOpts is bind's and unbind's { mode, args, remap }; mode is "n" when
	// left out.
	bindOpts := func(l *lua.LState, n int) (*lua.LTable, bool, bool) {
		opts := l.OptTable(n, l.NewTable())
		mode := opts.RawGetString("mode")
		if mode == lua.LNil {
			mode = lua.LString("n")
		}
		normal, insert := modeOf(mode)
		return opts, normal, insert
	}
	L.SetField(nh, "bind", L.NewFunction(func(l *lua.LState) int {
		opts, normal, insert := bindOpts(l, 3)
		if !normal && !insert {
			return 0
		}
		op := mapOp{lhs: l.CheckString(1), remap: lua.LVAsBool(opts.RawGetString("remap")), ft: lua.LVAsString(opts.RawGetString("ft"))}
		switch target := l.Get(2).(type) {
		case *lua.LFunction:
			op.fn = func(int) {
				if err := L.CallByParam(lua.P{Fn: target, NRet: 0, Protect: true}); err != nil {
					a.notify(err.Error(), a.th.Alert)
				}
			}
		case lua.LString:
			// An action has a dot in its name, or is init.lua's; anything
			// else is keys or an ex command, as in keymap.set.
			name := string(target)
			if _, mine := a.tuiActions[name]; !mine && !strings.Contains(name, ".") || strings.ContainsAny(name, "<: ") {
				op.rhs = name
				break
			}
			args, _ := goValue(opts.RawGetString("args")).(map[string]any)
			op.fn = func(int) {
				if out, err := a.runAction(name, args); err != nil {
					a.notify(err.Error(), a.th.Alert)
				} else if out != nil {
					b, _ := json.Marshal(out)
					a.notify(string(b), a.th.Fg)
				}
			}
		default:
			l.ArgError(2, "an action name, keys, an ex command or a function")
		}
		add(op, normal, insert)
		return 0
	}))
	L.SetField(nh, "unbind", L.NewFunction(func(l *lua.LState) int {
		opts, normal, insert := bindOpts(l, 2)
		add(mapOp{lhs: l.CheckString(1), del: true, ft: lua.LVAsString(opts.RawGetString("ft"))}, normal, insert)
		return 0
	}))
	L.SetField(nh, "action", L.NewFunction(func(l *lua.LState) int {
		t := l.CheckTable(1)
		// The server runs the others, as it read the same file; the TUI keeps
		// their names, so a bind knows them.
		act := tuiAction{Action: model.Action{Name: lua.LVAsString(t.RawGetString("name")),
			Title: lua.LVAsString(t.RawGetString("title")), Where: "hub"}}
		if lua.LVAsString(t.RawGetString("where")) == "tui" {
			act.Where = "tui"
		}
		if act.Name == "" {
			l.ArgError(1, "an action needs a name")
		}
		if args, ok := t.RawGetString("args").(*lua.LTable); ok {
			act.Args = map[string]string{}
			args.ForEach(func(k, v lua.LValue) { act.Args[k.String()] = v.String() })
		}
		fn, ok := t.RawGetString("run").(*lua.LFunction)
		if !ok {
			l.ArgError(1, "an action needs run = function(ctx, args) ... end")
		}
		if act.Where == "tui" {
			act.fn = fn
		}
		if a.tuiActions == nil {
			a.tuiActions = map[string]tuiAction{}
		}
		a.tuiActions[act.Name] = act
		return 0
	}))
	L.SetField(nh, "call", L.NewFunction(func(l *lua.LState) int {
		name := l.CheckString(1)
		args, _ := goValue(l.OptTable(2, l.NewTable())).(map[string]any)
		out, err := a.runAction(name, args)
		if err != nil {
			l.RaiseError("%s: %v", name, err)
		}
		l.Push(luaValue(l, out))
		return 1
	}))
	notify := L.NewFunction(func(l *lua.LState) int {
		a.notify(l.CheckString(1), a.th.Fg)
		return 0
	})
	L.SetField(nh, "notify", notify)
	ui := L.NewTable()
	L.SetField(ui, "notify", notify)
	L.SetField(ui, "select", L.NewFunction(a.luaSelect))
	L.SetField(nh, "ui", ui)
	// The server runs these: while init.lua loads they do nothing here, and a
	// TUI action that calls one fails.
	for _, k := range []string{"on", "system", "defer"} {
		L.SetField(nh, k, L.NewFunction(func(l *lua.LState) int {
			if !a.cfgLoading {
				l.RaiseError("neoharness.%s runs in the server; make the action without where = \"tui\"", k)
			}
			return 0
		}))
	}
	js := L.NewTable()
	L.SetField(js, "encode", L.NewFunction(func(l *lua.LState) int {
		b, err := json.Marshal(goValue(l.Get(1)))
		if err != nil {
			l.RaiseError("%v", err)
		}
		l.Push(lua.LString(b))
		return 1
	}))
	L.SetField(js, "decode", L.NewFunction(func(l *lua.LState) int {
		var x any
		if err := json.Unmarshal([]byte(l.CheckString(1)), &x); err != nil {
			l.RaiseError("%v", err)
		}
		l.Push(luaValue(l, x))
		return 1
	}))
	L.SetField(nh, "json", js)
	L.SetField(nh, "hl", L.NewFunction(func(l *lua.LState) int {
		if err := a.setHighlight(l.CheckString(1), l.CheckTable(2)); err != nil {
			a.notify(fmt.Sprintf("%s: %v", a.cfgName, err), a.th.Wait)
		}
		return 0
	}))
	L.SetField(nh, "cmd", L.NewFunction(func(l *lua.LState) int {
		line := strings.TrimPrefix(strings.TrimSpace(l.CheckString(1)), ":")
		if line == "" {
			return 0
		}
		if a.cfgLoading {
			a.cfgCmds = append(a.cfgCmds, line)
		} else {
			a.exec(line)
		}
		return 0
	}))
}

// bufFT is a buffer's filetype, for bind's ft.
func bufFT(b *Buffer) string {
	switch b.Kind {
	case KindGit:
		return "diff"
	case KindChat:
		return "chat"
	case KindArtifact:
		return "artifact"
	case KindTool:
		return "tool"
	}
	return ""
}

// opt is a neoharness.o option, nil when it is not set.
func (a *App) opt(name string) lua.LValue {
	if a.lua == nil {
		return lua.LNil
	}
	o, _ := a.lua.GetField(a.lua.GetGlobal("neoharness"), "o").(*lua.LTable)
	if o == nil {
		return lua.LNil
	}
	return o.RawGetString(name)
}

// option is a neoharness.o option that is on or off.
func (a *App) option(name string) bool {
	return lua.LVAsBool(a.opt(name))
}

// equalAlways is Neovim's equalalways: after a split or a close, the windows
// get the same width (vert) or height.
func (a *App) equalAlways(vert bool) {
	if a.option("equalalways") {
		a.root.equalize(vert)
	}
}

// leader is neoharness.o.leader as a key name, <Space> when it is not set.
func (a *App) leader() string {
	if s, ok := a.opt("leader").(lua.LString); ok && s != "" && s != " " {
		return strings.Join(parseKeys(string(s), "<Space>"), "")
	}
	return "<Space>"
}

// buildMaps makes the bindings: the Go ones, defaults.lua's maps with the
// leader the user set, and the user's maps over them. A map that is not
// remap reaches the first two only (baseBinds).
func (a *App) buildMaps() {
	leader := a.leader()
	apply := func(b map[string]func(int), op mapOp) {
		ld := op.leader
		if ld == "" {
			ld = leader
		}
		lhs := strings.Join(parseKeys(op.lhs, ld), "")
		if op.del {
			delete(b, lhs)
			return
		}
		fn := op.fn
		if fn == nil {
			keys := parseKeys(op.rhs, ld)
			if len(keys) == 1 && strings.HasPrefix(keys[0], "<Plug>") {
				if fn = a.builtin[keys[0]]; fn == nil {
					a.notify(fmt.Sprintf("no %s", keys[0]), a.th.Wait)
					return
				}
			} else {
				fn = func(int) { a.feed(keys, op.remap) }
			}
		}
		b[lhs] = fn
	}
	base := maps.Clone(a.builtin)
	a.imaps = map[string]func(int){}
	for _, op := range a.defaultMaps {
		if op.insert {
			apply(a.imaps, op)
		} else if op.ft == "" {
			apply(base, op)
		}
	}
	a.baseBinds = base
	a.binds = maps.Clone(base)
	for _, op := range a.userMaps {
		if op.insert {
			apply(a.imaps, op)
		} else if op.ft == "" {
			apply(a.binds, op)
		}
	}
	// A filetype's maps go over the global ones, the user's over the
	// defaults'.
	a.ftBinds, a.ftBase = map[string]map[string]func(int){}, map[string]map[string]func(int){}
	for i, op := range slices.Concat(a.defaultMaps, a.userMaps) {
		if op.insert || op.ft == "" {
			continue
		}
		if a.ftBinds[op.ft] == nil {
			a.ftBinds[op.ft], a.ftBase[op.ft] = maps.Clone(a.binds), maps.Clone(a.baseBinds)
		}
		apply(a.ftBinds[op.ft], op)
		if i < len(a.defaultMaps) {
			apply(a.ftBase[op.ft], op)
		}
	}
}

// insertMap holds keys in Insert that start an Insert map, as Neovim does
// for timeoutlen: the map runs when they make its keys, else they go in as
// typed. It reports that it took the key.
func (a *App) insertMap(ev *tcell.EventKey, k string) bool {
	if a.mode != modeInsert || len(a.imaps) == 0 || a.noremap > 0 || a.iflush {
		return false
	}
	a.iheld = append(a.iheld, ev)
	a.ikeys = append(a.ikeys, k)
	seq := strings.Join(a.ikeys, "")
	fn, exact := a.imaps[seq]
	longer := false
	for s := range a.imaps {
		if len(s) > len(seq) && strings.HasPrefix(s, seq) {
			longer = true
			break
		}
	}
	switch {
	case exact && !longer:
		a.iheld, a.ikeys = nil, nil
		fn(0)
	case longer:
		a.pendSeq++
		seqID := a.pendSeq
		time.AfterFunc(timeoutLen, func() { _ = a.s.PostEvent(evKeyTimeout{seqID}) })
	default:
		a.flushInsert(false)
	}
	return true
}

// flushInsert ends a wait for an Insert map: a whole map runs, after a
// timeout, else the held keys go in as typed.
func (a *App) flushInsert(timeout bool) {
	held, seq := a.iheld, strings.Join(a.ikeys, "")
	a.iheld, a.ikeys = nil, nil
	if fn, ok := a.imaps[seq]; ok && timeout {
		fn(0)
		return
	}
	a.iflush = true
	for _, ev := range held {
		a.key(ev)
	}
	a.iflush = false
}

// feed types a map's keys. A map that is not remap reaches only the default
// bindings, as nnoremap does. The keys are not recorded again for q and .:
// the key that started the map was.
func (a *App) feed(keys []string, remap bool) {
	if a.playing >= maxMacroDepth {
		return
	}
	replaying := a.replaying
	a.playing++
	a.replaying = true
	if !remap {
		a.noremap++
	}
	for _, k := range keys {
		a.key(keyEvent(k))
	}
	if !remap {
		a.noremap--
	}
	a.replaying = replaying
	a.playing--
}

// bindings are the maps a key sequence is looked up in: only the defaults
// inside a map that is not remap.
func (a *App) bindings() map[string]func(int) {
	if a.cur != nil {
		if ft := bufFT(a.cur.Buf); a.ftBinds[ft] != nil {
			if a.noremap > 0 {
				return a.ftBase[ft]
			}
			return a.ftBinds[ft]
		}
	}
	if a.noremap > 0 && a.baseBinds != nil {
		return a.baseBinds
	}
	return a.binds
}

// setHighlight is neoharness.hl: it sets a theme color.
func (a *App) setHighlight(group string, opts *lua.LTable) error {
	th := a.th
	groups := map[string]*tcell.Style{
		"Fg": &th.Fg, "Fg2": &th.Fg2, "Fg3": &th.Fg3,
		"Accent": &th.Accent, "Wait": &th.Wait, "Alert": &th.Alert,
		"Run": &th.Run, "Done": &th.Done, "Peer": &th.Peer,
		"CursorLine": &th.CursorLine, "Selection": &th.Selection,
		"StatusLine": &th.StatusLine, "StatusLineNC": &th.StatusLineNC,
		"Search": &th.Search, "CurSearch": &th.CurSearch,
		"Separator": &th.Separator, "Code": &th.Code,
		"DiffAdd": &th.DiffAdd, "DiffDelete": &th.DiffDelete, "DiffText": &th.DiffText,
		// The Rose Pine names from before the roles, so an older init.lua loads.
		"Text": &th.Fg, "Subtle": &th.Fg2, "Muted": &th.Fg3, "Iris": &th.Accent,
		"Gold": &th.Wait, "Love": &th.Alert, "Foam": &th.Run, "Pine": &th.Done, "Rose": &th.Peer,
	}
	st, ok := groups[group]
	if !ok {
		return fmt.Errorf("no highlight group %q", group)
	}
	// NO_COLOR asks for no colors, from any config.
	if th.NoColor {
		return nil
	}
	out := tcell.StyleDefault
	for _, key := range []string{"fg", "bg"} {
		color := tcell.ColorDefault
		if v, ok := opts.RawGetString("cterm" + key).(lua.LNumber); ok && !th.TrueColor {
			color = tcell.PaletteColor(int(v))
		} else if v, ok := opts.RawGetString(key).(lua.LString); ok {
			color = tcell.GetColor(string(v))
			if color == tcell.ColorDefault && !strings.EqualFold(string(v), "default") {
				return fmt.Errorf("%s: no color %q", group, v)
			}
		} else {
			continue
		}
		if key == "fg" {
			out = out.Foreground(color)
		} else {
			out = out.Background(color)
		}
	}
	out = out.Bold(lua.LVAsBool(opts.RawGetString("bold"))).
		Italic(lua.LVAsBool(opts.RawGetString("italic"))).
		Underline(lua.LVAsBool(opts.RawGetString("underline")))
	*st = out
	return nil
}

// parseKeys splits keys written as in Neovim into key names as keyName
// writes them: "<leader>t" with leader <Space> is <Space> and t, "<c-w>v" is
// <C-w> and v. A < that does not start a key name is the key <.
func parseKeys(s, leader string) []string {
	var out []string
	for len(s) > 0 {
		if strings.HasPrefix(s, "<Plug>(") {
			if end := strings.IndexByte(s, ')'); end > 0 {
				out = append(out, s[:end+1])
				s = s[end+1:]
				continue
			}
		}
		if s[0] == '<' {
			if end := strings.IndexByte(s, '>'); end > 1 {
				if k, ok := keyNotation(s[1:end], leader); ok {
					out = append(out, k)
					s = s[end+1:]
					continue
				}
			}
		}
		r := []rune(s)[0]
		out = append(out, string(r))
		s = s[len(string(r)):]
	}
	return out
}

// keyNotation is the key name for a <...> name, in any case.
func keyNotation(name, leader string) (string, bool) {
	low := strings.ToLower(name)
	switch low {
	case "leader":
		return leader, true
	case "cr", "enter", "return":
		return "<CR>", true
	case "s-cr":
		return "<S-CR>", true
	case "esc":
		return "<Esc>", true
	case "space":
		return "<Space>", true
	case "tab":
		return "<Tab>", true
	case "s-tab":
		return "<S-Tab>", true
	case "bs":
		return "<BS>", true
	case "del":
		return "<Del>", true
	case "lt":
		return "<", true
	case "bar":
		return "|", true
	case "up", "down", "left", "right", "home", "end":
		return "<" + strings.ToUpper(low[:1]) + low[1:] + ">", true
	case "pageup", "pagedown":
		return map[string]string{"pageup": "<PageUp>", "pagedown": "<PageDown>"}[low], true
	case "c-^":
		return "<C-^>", true
	}
	if len(low) == 3 && strings.HasPrefix(low, "c-") && low[2] >= 'a' && low[2] <= 'z' {
		return "<C-" + low[2:] + ">", true
	}
	return "", false
}

// keyEvent is the key event for a key name, the other way from keyName.
func keyEvent(k string) *tcell.EventKey {
	named := map[string]tcell.Key{
		"<CR>": tcell.KeyEnter, "<Esc>": tcell.KeyEscape, "<Tab>": tcell.KeyTab, "<S-Tab>": tcell.KeyBacktab,
		"<BS>": tcell.KeyBackspace2, "<Del>": tcell.KeyDelete, "<Up>": tcell.KeyUp, "<Down>": tcell.KeyDown,
		"<Left>": tcell.KeyLeft, "<Right>": tcell.KeyRight, "<Home>": tcell.KeyHome, "<End>": tcell.KeyEnd,
		"<PageUp>": tcell.KeyPgUp, "<PageDown>": tcell.KeyPgDn, "<C-^>": tcell.KeyCtrlCarat,
	}
	switch {
	case k == "<Space>":
		return tcell.NewEventKey(tcell.KeyRune, ' ', tcell.ModNone)
	case k == "<S-CR>":
		return tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModShift)
	case named[k] != 0:
		return tcell.NewEventKey(named[k], 0, tcell.ModNone)
	case len(k) == 5 && strings.HasPrefix(k, "<C-"):
		return tcell.NewEventKey(tcell.KeyCtrlA+tcell.Key(k[3]-'a'), 0, tcell.ModNone)
	}
	return tcell.NewEventKey(tcell.KeyRune, []rune(k)[0], tcell.ModNone)
}
