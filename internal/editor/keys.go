package editor

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// Idle says no command is being typed in Normal.
func (ed *Editor) Idle() bool {
	k := &ed.Keys
	return ed.Mode == ModeNormal && len(k.pending) == 0 && k.Count == 0 && k.Op == 0 && k.Waiting == nil
}

// TimedOut ends the wait of a key sequence, unless a key came after seq.
func (ed *Editor) TimedOut(seq int) {
	switch {
	case seq != ed.Keys.PendSeq:
	case len(ed.Keys.ikeys) > 0:
		ed.flushInsert(true)
	case len(ed.Keys.pending) > 0:
		ed.flushPending()
	}
}

// Key takes one key, in any mode.
func (ed *Editor) Key(ev *tcell.EventKey) {
	// A fast <Esc> and the next key reach us as one Alt+key. Nothing is bound
	// to Alt with a printable rune, so they are the two keys, as Neovim reads
	// them: <Esc>:w in Insert saves, and <Esc>: in Normal starts a command.
	if ev.Key() == tcell.KeyRune && ev.Modifiers()&tcell.ModAlt != 0 && unicode.IsPrint(ev.Rune()) {
		ed.Key(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		ed.Key(tcell.NewEventKey(tcell.KeyRune, ev.Rune(), tcell.ModNone))
		return
	}
	// The same for a control key: <Esc><C-o> leaves Visual, then goes back.
	// Alt+<CR> is not split; it is a new line in Insert.
	if c := ev.Key(); ev.Modifiers()&tcell.ModAlt != 0 && (c >= tcell.KeyCtrlA && c <= tcell.KeyCtrlZ && c != tcell.KeyEnter || c == tcell.KeyCtrlCarat) {
		ed.Key(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		ed.Key(tcell.NewEventKey(c, ev.Rune(), ev.Modifiers()&^tcell.ModAlt))
		return
	}
	k := keyName(ev)
	if k == "" {
		return
	}
	ed.Cur.ByMouse = false
	if ed.host.KeyFirst(k) {
		return
	}
	// Record changes in the source so a repeat works on rendered rows too.
	b := ed.Cur.Buf
	text := repeatEditor(b)
	recording := (b.Edit() != nil || ed.Cur.InPrompt) && !ed.Keys.replaying
	if ed.Keys.RecordInto != 0 && ed.Keys.playing == 0 {
		if k == "q" && ed.Idle() {
			ed.Keys.RecordInto = 0
			return
		}
		ed.Keys.macros[ed.Keys.RecordInto] = append(ed.Keys.macros[ed.Keys.RecordInto], ev)
	}
	if ed.insertMap(ev, k) {
		return
	}
	if recording {
		if ed.Idle() {
			ed.Keys.rec, ed.Keys.recRev = nil, 0
			ed.Keys.recEditor = text
			if text != nil {
				ed.Keys.recRev = text.Rev
			}
		}
		ed.Keys.rec = append(ed.Keys.rec, ev)
	}
	ed.dispatch(k, ev)
	// A window that shows another buffer drops its selection.
	if ed.Mode == ModeVisual && ed.Cur.Vmode == 0 {
		ed.Mode = ModeNormal
	}
	ed.Settle(ed.Cur)
	// A change ends back in Normal; its keys are what `.` types again.
	if recording && ed.Idle() && ed.Cur.Buf == b {
		if text := repeatEditor(b); text != nil && text == ed.Keys.recEditor && text.Rev != ed.Keys.recRev && !ed.Keys.noRepeat {
			ed.Keys.lastChange = slices.Clone(ed.Keys.rec)
		}
		ed.Keys.noRepeat = false
	}
}

func repeatEditor(b *buffers.Buffer) *buffers.Editor {
	if b.Edit() == nil && b.Prompt() != nil {
		return b.Prompt().Editor
	}
	return b.Edit()
}

func (ed *Editor) dispatch(k string, ev *tcell.EventKey) {
	if f := ed.Keys.Waiting; f != nil {
		ed.Keys.Waiting = nil
		if ev.Key() == tcell.KeyRune {
			f(ev.Rune())
		}
		return
	}
	switch ed.Mode {
	case ModeInsert:
		ed.InsertKey(k, ev)
	case ModeCommand, ModePicker:
		ed.host.ModeKey(k, ev)
	default:
		ed.normalKey(k)
	}
}

// maxCount is the largest count, as in Neovim.
const maxCount = 999_999_999

// maxMacroDepth stops a macro that plays itself.
const maxMacroDepth = 100

// macro is q{a-z}, which records the keys that follow into a register until
// the next q, and @{a-z}, which types them again n times. @@ plays the last
// one again.
func (ed *Editor) macro(m string, r rune, n int) {
	if m == "q" {
		if r >= 'a' && r <= 'z' {
			if ed.Keys.macros == nil {
				ed.Keys.macros = map[rune][]*tcell.EventKey{}
			}
			ed.Keys.RecordInto, ed.Keys.macros[r] = r, nil
		}
		return
	}
	if r == '@' {
		r = ed.Keys.lastMacro
	}
	keys := ed.Keys.macros[r]
	if len(keys) == 0 || ed.Keys.playing >= maxMacroDepth {
		return
	}
	ed.Keys.lastMacro = r
	ed.Keys.playing++
	for range max(n, 1) {
		for _, ev := range keys {
			ed.Key(ev)
		}
	}
	ed.Keys.playing--
}

// repeat is `.`: it types the last change again. In Visual the keys would mean
// something else.
func (ed *Editor) repeat() {
	if ed.Mode == ModeVisual || ed.Cur.Buf.Edit() == nil && !ed.Cur.InPrompt || len(ed.Keys.lastChange) == 0 {
		return
	}
	ed.Keys.replaying = true
	for _, ev := range ed.Keys.lastChange {
		ed.Key(ev)
	}
	ed.Keys.replaying = false
	ed.Keys.noRepeat = true
}

// normalKey takes a key in Normal or Visual, as Neovim's normal_execute does:
// digits are a count, the key after an operator is what it works on, and the
// rest is looked up in the bindings.
func (ed *Editor) normalKey(k string) {
	s := &ed.Keys
	if len(s.pending) == 0 && len(k) == 1 && unicode.IsDigit(rune(k[0])) && (k != "0" || s.Count > 0) {
		s.Count = min(s.Count*10+int(k[0]-'0'), maxCount)
		return
	}
	if s.Op != 0 {
		ed.operand(k)
		return
	}
	s.pending = append(s.pending, k)
	for seq := range ed.bindings() {
		if startsWithKeys(seq, s.pending) {
			s.PendSeq++
			ed.host.KeyTimeout(timeoutLen, s.PendSeq)
			return
		}
	}
	ed.flushPending()
}

// flushPending runs the longest binding that the pending keys start with, and
// types the keys after it again. So a map ca does not stop c and w.
func (ed *Editor) flushPending() {
	keys, n, binds := ed.Keys.pending, ed.Keys.Count, ed.bindings()
	ed.Keys.pending, ed.Keys.Count = nil, 0
	for i := len(keys); i > 0; i-- {
		seq := strings.Join(keys[:i], "")
		if fn, ok := binds[seq]; ok {
			ed.run(seq, fn, n)
			for _, k := range keys[i:] {
				ed.dispatch(k, KeyEvent(k))
			}
			return
		}
	}
}

// run calls a binding. A key that reads or moves in the transcript takes
// the cursor out of the prompt first.
func (ed *Editor) run(seq string, fn func(int), n int) {
	if ed.Cur.InPrompt && transcriptKeys[seq] && ed.Mode != ModeVisual {
		ed.LeavePrompt(ed.Cur)
	}
	fn(n)
	if ed.Keys.Waiting != nil {
		ed.Keys.WaitKeys = typedKeys(seq, n)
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
func (ed *Editor) normalBindings() map[string]func(n int) {
	w := func() *Window { return ed.Cur }
	binds := map[string]func(int){
		"j":          func(n int) { ed.Move(w(), max(n, 1)) },
		"<Down>":     func(n int) { ed.Move(w(), max(n, 1)) },
		"k":          func(n int) { ed.Move(w(), -max(n, 1)) },
		"<Up>":       func(n int) { ed.Move(w(), -max(n, 1)) },
		"gg":         func(n int) { ed.goLine(w(), max(n, 1)) },
		"G":          func(n int) { ed.GoEnd(w(), n) },
		"<C-d>":      func(int) { ed.Move(w(), w().TextH/2); Center(w()) },
		"<C-u>":      func(int) { ed.Move(w(), -w().TextH/2); Center(w()) },
		"<C-f>":      func(int) { ed.Move(w(), w().TextH) },
		"<PageDown>": func(int) { ed.Move(w(), w().TextH) },
		"<C-b>":      func(int) { ed.Move(w(), -w().TextH) },
		"<PageUp>":   func(int) { ed.Move(w(), -w().TextH) },
		"zt":         func(int) { w().Top = w().Cur },
		"zz":         func(int) { Center(w()) },
		"zb":         func(int) { w().Top = max(w().Cur-w().TextH+1, 0) },
		"]m":         func(n int) { ed.nextMsg(w(), max(n, 1)) },
		"[m":         func(n int) { ed.nextMsg(w(), -max(n, 1)) },
		"<C-^>":      func(int) { ed.alternate() },
		"<C-o>":      func(int) { ed.jumpBack() },
		"v":          func(int) { ed.Visual('v') },
		"V":          func(int) { ed.Visual('V') },
		"i":          func(int) { ed.insertOrObject('i') },
		"a":          func(int) { ed.insertOrObject('a') },
		"o":          func(int) { ed.Insert('o') },
		"O":          func(int) { ed.Insert('O') },
		"A":          func(int) { ed.Insert('A') },
		"I":          func(int) { ed.Insert('I') },
		".":          func(int) { ed.repeat() },
		"r": func(n int) {
			if ed.Cur.Buf.Edit() != nil || ed.Cur.InPrompt {
				ed.Keys.Waiting = func(r rune) { ed.replace(r, n) }
			}
		},
		"m":          func(int) { ed.Keys.Waiting = func(r rune) { ed.mark("m", r) } },
		"'":          func(int) { ed.Keys.Waiting = func(r rune) { ed.mark("'", r) } },
		"`":          func(int) { ed.Keys.Waiting = func(r rune) { ed.mark("`", r) } },
		"<C-w>w":     func(int) { ed.cycleWindow(1) },
		"<C-w><C-w>": func(int) { ed.cycleWindow(1) },
		"<C-w>W":     func(int) { ed.cycleWindow(-1) },
		"<C-w>h":     func(int) { ed.focusDir('h') },
		"<C-w>j":     func(int) { ed.focusDir('j') },
		"<C-w>k":     func(int) { ed.focusDir('k') },
		"<C-w>l":     func(int) { ed.focusDir('l') },
		"<C-w>v":     func(int) { ed.SplitCur(true, nil) },
		"<C-w>s":     func(int) { ed.SplitCur(false, nil) },
		"<C-w>o":     func(int) { ed.Only() },
		"<C-w>=":     func(int) { ed.Root.equalize(true); ed.Root.equalize(false) },
		"<Esc>":      func(int) { ed.Escape() },
		"q":          func(int) { ed.Keys.Waiting = func(r rune) { ed.macro("q", r, 0) } },
		"@":          func(n int) { ed.Keys.Waiting = func(r rune) { ed.macro("@", r, n) } },
	}
	ed.motionBinds(binds)
	ed.changeBinds(binds)
	return binds
}
