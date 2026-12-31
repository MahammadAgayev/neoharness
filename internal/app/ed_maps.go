package app

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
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

// bufFT is a buffer's filetype, for bind's ft.
func bufFT(b *buffers.Buffer) string {
	switch b.Kind {
	case buffers.KindReview:
		return "diff"
	case buffers.KindGit:
		return "stage"
	case buffers.KindChat:
		return "chat"
	case buffers.KindFile:
		if b.Edit().Plain() {
			return "file"
		}
		return "markdown"
	case buffers.KindTool:
		return "tool"
	}
	return ""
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
func (a *Editor) buildMaps(leader string, defaults, userMaps []mapOp) {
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
			fn = func(int) { a.feed(keys, op.remap) }
		}
		b[lhs] = fn
	}
	base := maps.Clone(a.maps.builtin)
	a.maps.imaps = map[string]func(int){}
	for _, op := range defaults {
		if op.insert {
			apply(a.maps.imaps, op)
		} else if op.ft == "" {
			apply(base, op)
		}
	}
	a.maps.baseBinds = base
	a.maps.binds = maps.Clone(base)
	for _, op := range userMaps {
		if op.insert {
			apply(a.maps.imaps, op)
		} else if op.ft == "" {
			apply(a.maps.binds, op)
		}
	}
	// A filetype's maps go over the global ones, the user's over the
	// defaults'.
	a.maps.ftBinds, a.maps.ftBase = map[string]map[string]func(int){}, map[string]map[string]func(int){}
	ops := slices.Concat(defaults, userMaps)
	types := map[string]bool{"markdown": true}
	for _, op := range ops {
		if !op.insert && op.ft != "" {
			types[op.ft] = true
		}
	}
	for ft := range types {
		a.maps.ftBinds[ft], a.maps.ftBase[ft] = maps.Clone(a.maps.binds), maps.Clone(a.maps.baseBinds)
		for i, op := range ops {
			if op.insert || (op.ft != ft && !(ft == "markdown" && op.ft == "file")) {
				continue
			}
			apply(a.maps.ftBinds[ft], op)
			if i < len(defaults) {
				apply(a.maps.ftBase[ft], op)
			}
		}
	}
}

// insertMap holds keys in Insert that start an Insert map, as Neovim does
// for timeoutlen: the map runs when they make its keys, else they go in as
// typed. It reports that it took the key.
func (a *Editor) insertMap(ev *tcell.EventKey, k string) bool {
	if a.mode != modeInsert || len(a.maps.imaps) == 0 || a.maps.noremap > 0 || a.keys.iflush {
		return false
	}
	a.keys.iheld = append(a.keys.iheld, ev)
	a.keys.ikeys = append(a.keys.ikeys, k)
	seq := strings.Join(a.keys.ikeys, "")
	fn, exact := a.maps.imaps[seq]
	longer := false
	for s := range a.maps.imaps {
		if startsWithKeys(s, a.keys.ikeys) {
			longer = true
			break
		}
	}
	switch {
	case exact && !longer:
		a.keys.iheld, a.keys.ikeys = nil, nil
		fn(0)
	case longer:
		a.keys.pendSeq++
		a.host.KeyTimeout(timeoutLen, a.keys.pendSeq)
	default:
		a.flushInsert(false)
	}
	return true
}

// flushInsert ends a wait for an Insert map: a whole map runs, after a
// timeout, else the held keys go in as typed.
func (a *Editor) flushInsert(timeout bool) {
	held, seq := a.keys.iheld, strings.Join(a.keys.ikeys, "")
	a.keys.iheld, a.keys.ikeys = nil, nil
	if fn, ok := a.maps.imaps[seq]; ok && timeout {
		fn(0)
		return
	}
	a.keys.iflush = true
	for _, ev := range held {
		a.key(ev)
	}
	a.keys.iflush = false
}

// feed types a map's keys. A map that is not remap reaches only the default
// bindings, as nnoremap does. The keys are not recorded again for q and .:
// the key that started the map was.
func (a *Editor) feed(keys []string, remap bool) {
	if a.keys.playing >= maxMacroDepth {
		return
	}
	replaying := a.keys.replaying
	a.keys.playing++
	a.keys.replaying = true
	if !remap {
		a.maps.noremap++
	}
	for _, k := range keys {
		a.key(keyEvent(k))
	}
	if !remap {
		a.maps.noremap--
	}
	a.keys.replaying = replaying
	a.keys.playing--
}

// bindings are the maps a key sequence is looked up in: only the defaults
// inside a map that is not remap.
func (a *Editor) bindings() map[string]func(int) {
	if a.cur != nil {
		if ft := bufFT(a.cur.Buf); a.maps.ftBinds[ft] != nil {
			if a.maps.noremap > 0 {
				return a.maps.ftBase[ft]
			}
			return a.maps.ftBinds[ft]
		}
	}
	if a.maps.noremap > 0 && a.maps.baseBinds != nil {
		return a.maps.baseBinds
	}
	return a.maps.binds
}

// parseKeys splits keys written as in Neovim into key names as keyName
// writes them: "<leader>t" with leader <Space> is <Space> and t, "<c-w>v" is
// <C-w> and v. A < that does not start a key name is the key <.
func parseKeys(s, leader string) []string {
	var out []string
	for len(s) > 0 {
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

// timeoutLen is how long a partial key sequence waits, like Neovim's
// 'timeoutlen'.
const timeoutLen = time.Second

// keyName writes a key in Vim notation: "j", "<C-w>", "<CR>", "<Space>".
func keyName(ev *tcell.EventKey) string {
	switch ev.Key() {
	case tcell.KeyRune:
		r := ev.Rune()
		if r == ' ' {
			return "<Space>"
		}
		if ev.Modifiers()&tcell.ModAlt != 0 {
			return "<M-" + string(r) + ">"
		}
		return string(r)
	case tcell.KeyEnter:
		if ev.Modifiers()&(tcell.ModAlt|tcell.ModShift) != 0 {
			return "<S-CR>"
		}
		return "<CR>"
	case tcell.KeyEscape:
		return "<Esc>"
	case tcell.KeyTab:
		return "<Tab>"
	case tcell.KeyBacktab:
		return "<S-Tab>"
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		return "<BS>"
	case tcell.KeyDelete:
		return "<Del>"
	case tcell.KeyUp:
		return "<Up>"
	case tcell.KeyDown:
		return "<Down>"
	case tcell.KeyLeft:
		return "<Left>"
	case tcell.KeyRight:
		return "<Right>"
	case tcell.KeyHome:
		return "<Home>"
	case tcell.KeyEnd:
		return "<End>"
	case tcell.KeyPgUp:
		return "<PageUp>"
	case tcell.KeyPgDn:
		return "<PageDown>"
	case tcell.KeyCtrlCarat:
		return "<C-^>"
	}
	if k := ev.Key(); k >= tcell.KeyCtrlA && k <= tcell.KeyCtrlZ {
		return "<C-" + string(rune('a'+int(k-tcell.KeyCtrlA))) + ">"
	}
	return ""
}

// startsWithKeys says the bound keys s start with keys and go on. It compares
// whole keys, as the key < is not the start of <C-w>.
func startsWithKeys(s string, keys []string) bool {
	ks := parseKeys(s, "")
	if len(ks) <= len(keys) {
		return false
	}
	for i, k := range keys {
		if ks[i] != k {
			return false
		}
	}
	return true
}
