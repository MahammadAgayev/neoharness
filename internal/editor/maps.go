package editor

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// MapOp is one bind or unbind. leader is the leader when it was made, as
// Neovim takes it then; "" in defaults.lua, whose maps take the leader the
// user's init.lua sets.
type MapOp struct {
	// ft limits the map to buffers of one filetype (BufFT), as a
	// buffer-local map from a FileType autocmd does in Neovim.
	Lhs, Rhs, Leader, Ft string
	Fn                   func(int)
	Remap, Del           bool
	Insert               bool
}

// BufFT is a buffer's filetype, for bind's ft.
func BufFT(b *buffers.Buffer) string {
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

func LeaderKey(s string) string {
	if s != "" && s != " " {
		return strings.Join(ParseKeys(s, "<Space>"), "")
	}
	return "<Space>"
}

// BuildMaps makes the bindings: the Go ones, defaults.lua's maps with the
// leader the user set, and the user's maps over them. A map that is not
// remap reaches the first two only (baseBinds).
func (ed *Editor) BuildMaps(leader string, defaults, userMaps []MapOp) {
	apply := func(b map[string]func(int), op MapOp) {
		ld := op.Leader
		if ld == "" {
			ld = leader
		}
		lhs := strings.Join(ParseKeys(op.Lhs, ld), "")
		if op.Del {
			delete(b, lhs)
			return
		}
		fn := op.Fn
		if fn == nil {
			keys := ParseKeys(op.Rhs, ld)
			fn = func(int) { ed.feed(keys, op.Remap) }
		}
		b[lhs] = fn
	}
	base := maps.Clone(ed.Maps.builtin)
	ed.Maps.imaps = map[string]func(int){}
	for _, op := range defaults {
		if op.Insert {
			apply(ed.Maps.imaps, op)
		} else if op.Ft == "" {
			apply(base, op)
		}
	}
	ed.Maps.baseBinds = base
	ed.Maps.Binds = maps.Clone(base)
	for _, op := range userMaps {
		if op.Insert {
			apply(ed.Maps.imaps, op)
		} else if op.Ft == "" {
			apply(ed.Maps.Binds, op)
		}
	}
	// A filetype's maps go over the global ones, the user's over the
	// defaults'.
	ed.Maps.ftBinds, ed.Maps.ftBase = map[string]map[string]func(int){}, map[string]map[string]func(int){}
	ops := slices.Concat(defaults, userMaps)
	types := map[string]bool{"markdown": true}
	for _, op := range ops {
		if !op.Insert && op.Ft != "" {
			types[op.Ft] = true
		}
	}
	for ft := range types {
		ed.Maps.ftBinds[ft], ed.Maps.ftBase[ft] = maps.Clone(ed.Maps.Binds), maps.Clone(ed.Maps.baseBinds)
		for i, op := range ops {
			if op.Insert || (op.Ft != ft && !(ft == "markdown" && op.Ft == "file")) {
				continue
			}
			apply(ed.Maps.ftBinds[ft], op)
			if i < len(defaults) {
				apply(ed.Maps.ftBase[ft], op)
			}
		}
	}
}

// insertMap holds keys in Insert that start an Insert map, as Neovim does
// for timeoutlen: the map runs when they make its keys, else they go in as
// typed. It reports that it took the key.
func (ed *Editor) insertMap(ev *tcell.EventKey, k string) bool {
	if ed.Mode != ModeInsert || len(ed.Maps.imaps) == 0 || ed.Maps.noremap > 0 || ed.Keys.iflush {
		return false
	}
	ed.Keys.iheld = append(ed.Keys.iheld, ev)
	ed.Keys.ikeys = append(ed.Keys.ikeys, k)
	seq := strings.Join(ed.Keys.ikeys, "")
	fn, exact := ed.Maps.imaps[seq]
	longer := false
	for s := range ed.Maps.imaps {
		if startsWithKeys(s, ed.Keys.ikeys) {
			longer = true
			break
		}
	}
	switch {
	case exact && !longer:
		ed.Keys.iheld, ed.Keys.ikeys = nil, nil
		fn(0)
	case longer:
		ed.Keys.PendSeq++
		ed.host.KeyTimeout(timeoutLen, ed.Keys.PendSeq)
	default:
		ed.flushInsert(false)
	}
	return true
}

// flushInsert ends a wait for an Insert map: a whole map runs, after a
// timeout, else the held keys go in as typed.
func (ed *Editor) flushInsert(timeout bool) {
	held, seq := ed.Keys.iheld, strings.Join(ed.Keys.ikeys, "")
	ed.Keys.iheld, ed.Keys.ikeys = nil, nil
	if fn, ok := ed.Maps.imaps[seq]; ok && timeout {
		fn(0)
		return
	}
	ed.Keys.iflush = true
	for _, ev := range held {
		ed.Key(ev)
	}
	ed.Keys.iflush = false
}

// feed types a map's keys. A map that is not remap reaches only the default
// bindings, as nnoremap does. The keys are not recorded again for q and .:
// the key that started the map was.
func (ed *Editor) feed(keys []string, remap bool) {
	if ed.Keys.playing >= maxMacroDepth {
		return
	}
	replaying := ed.Keys.replaying
	ed.Keys.playing++
	ed.Keys.replaying = true
	if !remap {
		ed.Maps.noremap++
	}
	for _, k := range keys {
		ed.Key(KeyEvent(k))
	}
	if !remap {
		ed.Maps.noremap--
	}
	ed.Keys.replaying = replaying
	ed.Keys.playing--
}

// bindings are the maps a key sequence is looked up in: only the defaults
// inside a map that is not remap.
func (ed *Editor) bindings() map[string]func(int) {
	if ed.Cur != nil {
		if ft := BufFT(ed.Cur.Buf); ed.Maps.ftBinds[ft] != nil {
			if ed.Maps.noremap > 0 {
				return ed.Maps.ftBase[ft]
			}
			return ed.Maps.ftBinds[ft]
		}
	}
	if ed.Maps.noremap > 0 && ed.Maps.baseBinds != nil {
		return ed.Maps.baseBinds
	}
	return ed.Maps.Binds
}

// ParseKeys splits keys written as in Neovim into key names as keyName
// writes them: "<leader>t" with leader <Space> is <Space> and t, "<c-w>v" is
// <C-w> and v. A < that does not start a key name is the key <.
func ParseKeys(s, leader string) []string {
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

// KeyEvent is the key event for a key name, the other way from keyName.
func KeyEvent(k string) *tcell.EventKey {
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
	ks := ParseKeys(s, "")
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
