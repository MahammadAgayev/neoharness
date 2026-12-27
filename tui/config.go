package tui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// mapOp is one bind or unbind. leader is the leader when it was made, as
// Neovim takes it then; "" in defaults.lua, whose maps take the leader the
// user's init.lua sets.
type mapOp struct {
	// ft limits the map to buffers of one filetype (bufFT), as a
	// buffer-local map from a FileType autocmd does in Neovim.
	lhs, rhs, leader, ft string
	fn                   func(int)
	remap, del           bool
	insert               bool
}

// reloadConfig is :reload. The server loads Lua first; its update then
// reloads every TUI, this one too.
func (a *App) reloadConfig() {
	if client, ok := a.c.(interface{ Reload() error }); ok {
		go func() { a.s.PostEventWait(evReload{client.Reload()}) }()
		return
	}
	a.loadPlugins(true)
}

type evReload struct{ err error }

func (evReload) When() time.Time { return time.Now() }

// bufFT is a buffer's filetype, for bind's ft.
func bufFT(b *Buffer) string {
	switch b.Kind {
	case KindGit:
		return "diff"
	case KindChat:
		return "chat"
	case KindArtifact:
		return "artifact"
	case KindFile:
		if b.Edit.plain {
			return "file"
		}
		return "markdown"
	case KindTool:
		return "tool"
	}
	return ""
}

// opt is a neoharness.o option, nil when it is not set.
func (a *App) opt(name string) any {
	if value, ok := a.plugins.liveOptions[name]; ok {
		return value
	}
	return a.plugins.Options[name]
}

// option is a neoharness.o option that is on or off.
func (a *App) option(name string) bool { return truthy(a.opt(name)) }

// truthy is Lua's: nil and false are not.
func truthy(v any) bool { return v != nil && v != false }

func (a *App) useTurnLayout() bool { return a.opt("chat_layout") == "turns" }

// equalAlways is Neovim's equalalways: after a split or a close, the windows
// get the same width (vert) or height.
func (a *App) equalAlways(vert bool) {
	if a.option("equalalways") {
		a.root.equalize(vert)
	}
}

// leader is neoharness.o.leader as a key name, <Space> when it is not set.
func (a *App) leader() string {
	s, _ := a.opt("leader").(string)
	return leaderKey(s)
}

func leaderKey(s string) string {
	if s != "" && s != " " {
		return strings.Join(parseKeys(s, "<Space>"), "")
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
	for _, op := range a.plugins.defaults {
		if op.insert {
			apply(a.imaps, op)
		} else if op.ft == "" {
			apply(base, op)
		}
	}
	a.baseBinds = base
	a.binds = maps.Clone(base)
	userMaps := a.plugins.maps
	for _, op := range userMaps {
		if op.insert {
			apply(a.imaps, op)
		} else if op.ft == "" {
			apply(a.binds, op)
		}
	}
	// A filetype's maps go over the global ones, the user's over the
	// defaults'.
	a.ftBinds, a.ftBase = map[string]map[string]func(int){}, map[string]map[string]func(int){}
	ops := slices.Concat(a.plugins.defaults, userMaps)
	types := map[string]bool{"markdown": true}
	for _, op := range ops {
		if !op.insert && op.ft != "" {
			types[op.ft] = true
		}
	}
	for ft := range types {
		a.ftBinds[ft], a.ftBase[ft] = maps.Clone(a.binds), maps.Clone(a.baseBinds)
		for i, op := range ops {
			if op.insert || (op.ft != ft && !(ft == "markdown" && (op.ft == "file" || op.ft == "artifact"))) {
				continue
			}
			apply(a.ftBinds[ft], op)
			if i < len(a.plugins.defaults) {
				apply(a.ftBase[ft], op)
			}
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
		if startsWithKeys(s, a.ikeys) {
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

func (a *App) highlight(group string) *tcell.Style {
	if group == "" {
		return nil
	}
	if style, ok := a.highlights[group]; ok {
		return &style
	}
	if style, ok := a.plugins.highlights[group]; ok {
		return &style
	}
	return a.themeHighlight(group)
}

func (a *App) themeHighlight(group string) *tcell.Style {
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
	return groups[group]
}

// setHighlight is neoharness.hl: it sets a theme color.
func (a *App) setHighlight(group string, opts map[string]any) error {
	if group == "" {
		return errors.New("a highlight group needs a name")
	}
	// NO_COLOR asks for no colors, from any config.
	if a.th.NoColor {
		return nil
	}
	style, err := highlightStyle(group, opts, a.th.TrueColor)
	if err != nil {
		return err
	}
	if st := a.themeHighlight(group); st != nil {
		*st = style
	} else {
		if a.highlights == nil {
			a.highlights = make(map[string]tcell.Style)
		}
		a.highlights[group] = style
	}
	return nil
}

func highlightStyle(group string, opts map[string]any, trueColor bool) (tcell.Style, error) {
	out := tcell.StyleDefault
	for _, key := range []string{"fg", "bg"} {
		color := tcell.ColorDefault
		if v, ok := opts["cterm"+key].(float64); ok && !trueColor {
			color = tcell.PaletteColor(int(v))
		} else if v, ok := opts[key].(string); ok {
			color = tcell.GetColor(v)
			if color == tcell.ColorDefault && !strings.EqualFold(v, "default") {
				return out, fmt.Errorf("%s: no color %q", group, v)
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
	out = out.Bold(truthy(opts["bold"])).Italic(truthy(opts["italic"])).Underline(truthy(opts["underline"]))
	if truthy(opts["strike"]) {
		out = out.StrikeThrough(true)
	}
	return out, nil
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
