package app

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// idle says no command is being typed in Normal.
func (a *Editor) idle() bool {
	k := &a.keys
	return a.mode == modeNormal && len(k.pending) == 0 && k.count == 0 && k.op == 0 && k.waiting == nil
}

// timedOut ends the wait of a key sequence, unless a key came after seq.
func (a *Editor) timedOut(seq int) {
	switch {
	case seq != a.keys.pendSeq:
	case len(a.keys.ikeys) > 0:
		a.flushInsert(true)
	case len(a.keys.pending) > 0:
		a.flushPending()
	}
}

// key takes one key, in any mode.
func (a *Editor) key(ev *tcell.EventKey) {
	// A fast <Esc> and the next key reach us as one Alt+key. Nothing is bound
	// to Alt with a printable rune, so they are the two keys, as Neovim reads
	// them: <Esc>:w in Insert saves, and <Esc>: in Normal starts a command.
	if ev.Key() == tcell.KeyRune && ev.Modifiers()&tcell.ModAlt != 0 && unicode.IsPrint(ev.Rune()) {
		a.key(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		a.key(tcell.NewEventKey(tcell.KeyRune, ev.Rune(), tcell.ModNone))
		return
	}
	// The same for a control key: <Esc><C-o> leaves Visual, then goes back.
	// Alt+<CR> is not split; it is a new line in Insert.
	if c := ev.Key(); ev.Modifiers()&tcell.ModAlt != 0 && (c >= tcell.KeyCtrlA && c <= tcell.KeyCtrlZ && c != tcell.KeyEnter || c == tcell.KeyCtrlCarat) {
		a.key(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		a.key(tcell.NewEventKey(c, ev.Rune(), ev.Modifiers()&^tcell.ModAlt))
		return
	}
	k := keyName(ev)
	if k == "" {
		return
	}
	a.cur.byMouse = false
	if a.host.KeyFirst(k) {
		return
	}
	// Record changes in the source so a repeat works on rendered rows too.
	b := a.cur.Buf
	text := repeatEditor(b)
	recording := (b.Edit() != nil || a.cur.inPrompt) && !a.keys.replaying
	if a.keys.recordInto != 0 && a.keys.playing == 0 {
		if k == "q" && a.idle() {
			a.keys.recordInto = 0
			return
		}
		a.keys.macros[a.keys.recordInto] = append(a.keys.macros[a.keys.recordInto], ev)
	}
	if a.insertMap(ev, k) {
		return
	}
	if recording {
		if a.idle() {
			a.keys.rec, a.keys.recRev = nil, 0
			a.keys.recEditor = text
			if text != nil {
				a.keys.recRev = text.Rev
			}
		}
		a.keys.rec = append(a.keys.rec, ev)
	}
	a.dispatch(k, ev)
	// A window that shows another buffer drops its selection.
	if a.mode == modeVisual && a.cur.vmode == 0 {
		a.mode = modeNormal
	}
	a.settle(a.cur)
	// A change ends back in Normal; its keys are what `.` types again.
	if recording && a.idle() && a.cur.Buf == b {
		if text := repeatEditor(b); text != nil && text == a.keys.recEditor && text.Rev != a.keys.recRev && !a.keys.noRepeat {
			a.keys.lastChange = slices.Clone(a.keys.rec)
		}
		a.keys.noRepeat = false
	}
}

func repeatEditor(b *buffers.Buffer) *buffers.Editor {
	if b.Edit() == nil && b.Prompt() != nil {
		return b.Prompt().Editor
	}
	return b.Edit()
}

func (a *Editor) dispatch(k string, ev *tcell.EventKey) {
	if f := a.keys.waiting; f != nil {
		a.keys.waiting = nil
		if ev.Key() == tcell.KeyRune {
			f(ev.Rune())
		}
		return
	}
	switch a.mode {
	case modeInsert:
		a.insertKey(k, ev)
	case modeCommand, modePicker:
		a.host.ModeKey(k, ev)
	default:
		a.normalKey(k)
	}
}

// maxCount is the largest count, as in Neovim.
const maxCount = 999_999_999

// maxMacroDepth stops a macro that plays itself.
const maxMacroDepth = 100

// macro is q{a-z}, which records the keys that follow into a register until
// the next q, and @{a-z}, which types them again n times. @@ plays the last
// one again.
func (a *Editor) macro(m string, r rune, n int) {
	if m == "q" {
		if r >= 'a' && r <= 'z' {
			if a.keys.macros == nil {
				a.keys.macros = map[rune][]*tcell.EventKey{}
			}
			a.keys.recordInto, a.keys.macros[r] = r, nil
		}
		return
	}
	if r == '@' {
		r = a.keys.lastMacro
	}
	keys := a.keys.macros[r]
	if len(keys) == 0 || a.keys.playing >= maxMacroDepth {
		return
	}
	a.keys.lastMacro = r
	a.keys.playing++
	for range max(n, 1) {
		for _, ev := range keys {
			a.key(ev)
		}
	}
	a.keys.playing--
}

// repeat is `.`: it types the last change again. In Visual the keys would mean
// something else.
func (a *Editor) repeat() {
	if a.mode == modeVisual || a.cur.Buf.Edit() == nil && !a.cur.inPrompt || len(a.keys.lastChange) == 0 {
		return
	}
	a.keys.replaying = true
	for _, ev := range a.keys.lastChange {
		a.key(ev)
	}
	a.keys.replaying = false
	a.keys.noRepeat = true
}

// normalKey takes a key in Normal or Visual, as Neovim's normal_execute does:
// digits are a count, the key after an operator is what it works on, and the
// rest is looked up in the bindings.
func (a *Editor) normalKey(k string) {
	s := &a.keys
	if len(s.pending) == 0 && len(k) == 1 && unicode.IsDigit(rune(k[0])) && (k != "0" || s.count > 0) {
		s.count = min(s.count*10+int(k[0]-'0'), maxCount)
		return
	}
	if s.op != 0 {
		a.operand(k)
		return
	}
	s.pending = append(s.pending, k)
	for seq := range a.bindings() {
		if startsWithKeys(seq, s.pending) {
			s.pendSeq++
			a.host.KeyTimeout(timeoutLen, s.pendSeq)
			return
		}
	}
	a.flushPending()
}

// flushPending runs the longest binding that the pending keys start with, and
// types the keys after it again. So a map ca does not stop c and w.
func (a *Editor) flushPending() {
	keys, n, binds := a.keys.pending, a.keys.count, a.bindings()
	a.keys.pending, a.keys.count = nil, 0
	for i := len(keys); i > 0; i-- {
		seq := strings.Join(keys[:i], "")
		if fn, ok := binds[seq]; ok {
			a.run(seq, fn, n)
			for _, k := range keys[i:] {
				a.dispatch(k, keyEvent(k))
			}
			return
		}
	}
}

// run calls a binding. A key that reads or moves in the transcript takes
// the cursor out of the prompt first.
func (a *Editor) run(seq string, fn func(int), n int) {
	if a.cur.inPrompt && transcriptKeys[seq] && a.mode != modeVisual {
		a.leavePrompt(a.cur)
	}
	fn(n)
	if a.keys.waiting != nil {
		a.keys.waitKeys = typedKeys(seq, n)
	}
}

// typedKeys is a command as typed: its count, if any, and its keys.
func typedKeys(keys string, n int) string {
	if n > 0 {
		return strconv.Itoa(n) + keys
	}
	return keys
}

// normalBindings are Normal and Visual mode sequences. Each takes the count
// typed before it (0 when none).
func (a *Editor) normalBindings() map[string]func(n int) {
	w := func() *Window { return a.cur }
	binds := map[string]func(int){
		"j":          func(n int) { a.move(w(), max(n, 1)) },
		"<Down>":     func(n int) { a.move(w(), max(n, 1)) },
		"k":          func(n int) { a.move(w(), -max(n, 1)) },
		"<Up>":       func(n int) { a.move(w(), -max(n, 1)) },
		"gg":         func(n int) { a.goLine(w(), max(n, 1)) },
		"G":          func(n int) { a.goEnd(w(), n) },
		"<C-d>":      func(int) { a.move(w(), w().textH/2); center(w()) },
		"<C-u>":      func(int) { a.move(w(), -w().textH/2); center(w()) },
		"<C-f>":      func(int) { a.move(w(), w().textH) },
		"<PageDown>": func(int) { a.move(w(), w().textH) },
		"<C-b>":      func(int) { a.move(w(), -w().textH) },
		"<PageUp>":   func(int) { a.move(w(), -w().textH) },
		"zt":         func(int) { w().Top = w().Cur },
		"zz":         func(int) { center(w()) },
		"zb":         func(int) { w().Top = max(w().Cur-w().textH+1, 0) },
		"]m":         func(n int) { a.nextMsg(w(), max(n, 1)) },
		"[m":         func(n int) { a.nextMsg(w(), -max(n, 1)) },
		"<C-^>":      func(int) { a.alternate() },
		"<C-o>":      func(int) { a.jumpBack() },
		"v":          func(int) { a.visual('v') },
		"V":          func(int) { a.visual('V') },
		"i":          func(int) { a.insertOrObject('i') },
		"a":          func(int) { a.insertOrObject('a') },
		"o":          func(int) { a.insert('o') },
		"O":          func(int) { a.insert('O') },
		"A":          func(int) { a.insert('A') },
		"I":          func(int) { a.insert('I') },
		".":          func(int) { a.repeat() },
		"r": func(n int) {
			if a.cur.Buf.Edit() != nil || a.cur.inPrompt {
				a.keys.waiting = func(r rune) { a.replace(r, n) }
			}
		},
		"m":          func(int) { a.keys.waiting = func(r rune) { a.mark("m", r) } },
		"'":          func(int) { a.keys.waiting = func(r rune) { a.mark("'", r) } },
		"`":          func(int) { a.keys.waiting = func(r rune) { a.mark("`", r) } },
		"<C-w>w":     func(int) { a.cycleWindow(1) },
		"<C-w><C-w>": func(int) { a.cycleWindow(1) },
		"<C-w>W":     func(int) { a.cycleWindow(-1) },
		"<C-w>h":     func(int) { a.focusDir('h') },
		"<C-w>j":     func(int) { a.focusDir('j') },
		"<C-w>k":     func(int) { a.focusDir('k') },
		"<C-w>l":     func(int) { a.focusDir('l') },
		"<C-w>v":     func(int) { a.splitCur(true, nil) },
		"<C-w>s":     func(int) { a.splitCur(false, nil) },
		"<C-w>o":     func(int) { a.only() },
		"<C-w>=":     func(int) { a.root.equalize(true); a.root.equalize(false) },
		"<Esc>":      func(int) { a.escape() },
		"q":          func(int) { a.keys.waiting = func(r rune) { a.macro("q", r, 0) } },
		"@":          func(n int) { a.keys.waiting = func(r rune) { a.macro("@", r, n) } },
	}
	a.motionBinds(binds)
	a.changeBinds(binds)
	return binds
}
