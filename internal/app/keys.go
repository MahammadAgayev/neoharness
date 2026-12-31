package app

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// keyBindings are the Normal and Visual sequences that need more than the
// editor. Each takes the count typed before it (0 when none).
func (a *App) keyBindings() map[string]func(n int) {
	w := func() *Window { return a.ed.cur }
	return map[string]func(int){
		"gx":     func(int) { a.openLink() },
		"gf":     func(int) { a.openPathAt() },
		"gO":     func(int) { a.outline() },
		"za":     func(int) { a.toggleFold(w()) },
		"]b":     func(n int) { a.cycleSession(max(n, 1)) },
		"]q":     func(n int) { a.nextWait(max(n, 1)) },
		"[q":     func(n int) { a.nextWait(-max(n, 1)) },
		"[b":     func(n int) { a.cycleSession(-max(n, 1)) },
		"]c":     func(n int) { a.diffJump(max(n, 1)) },
		"[c":     func(n int) { a.diffJump(-max(n, 1)) },
		"/":      func(int) { a.startCmd('/') },
		"?":      func(int) { a.startCmd('?') },
		":":      func(int) { a.startCmd(':') },
		"n":      func(int) { a.findNext(a.ed.searchDir()); center(w()) },
		"N":      func(int) { a.findNext(-a.ed.searchDir()); center(w()) },
		"<CR>":   func(int) { a.enter() },
		"K":      func(int) { a.hover() },
		"<C-v>":  func(int) { a.ctrlV() },
		"<C-x>":  func(int) { a.splitFromList(false) },
		"<C-w>c": func(int) { a.closeCur(false) },
		"<C-w>q": func(int) { a.closeCur(false) },
		"<C-c>":  func(int) { a.interrupt() },
	}
}

// outline is gO: a picker of the window's headings, or its messages in a
// chat, as Neovim's gO lists a document's outline.
func (a *App) outline() {
	w := a.ed.cur
	var items []pickItem
	// here is the entry the cursor is in, the last one at or above it.
	here := 0
	lines := w.Buf.Lines(a.ed.textWidth(w), a.th, a.ed.spin)
	for i, l := range lines {
		if !l.Msg {
			continue
		}
		if i <= w.Cur {
			here = len(items)
		}
		label := strings.TrimSpace(l.Text())
		// A session's message and a question start with a label line ("from
		// lint", "question"); the line under it says what it is about.
		if c := w.Buf.Chat(); c != nil && l.Item != buffers.PeerFoldRow && i+1 < len(lines) && c.FromSession(l.Block) {
			label = strings.TrimPrefix(label, "from ") + ": " + strings.TrimSpace(lines[i+1].Text())
		}
		items = append(items, pickItem{
			glyph: styled.Span{Text: "─", Style: a.th.Fg3},
			label: label,
			run:   func() { a.ed.moveTo(w, i); w.Follow = false; center(w) },
		})
	}
	if len(items) == 0 {
		a.notify("no headings here", a.th.Fg3)
		return
	}
	a.openPicker("outline", func(q string) []pickItem { return fuzzy(items, q) })
	a.picker.sel = here
}

// openPathAt is gf: it opens the file under the cursor.
func (a *App) openPathAt() {
	l := a.ed.line(a.ed.cur)
	if a.openMarkdownAt(l) {
		return
	}
	if a.ed.cur.Buf.Kind == buffers.KindReview {
		a.openChunkFile(l)
		return
	}
	if a.ed.cur.Buf.Kind == buffers.KindTool || a.ed.cur.Buf.Kind == buffers.KindGit {
		if l.Item == "" {
			a.notify("no file on this line", a.th.Fg3)
			return
		}
		a.editAt(l.Item, max(l.Src, 1))
		if a.ed.cur.Buf.Kind == buffers.KindGit {
			a.refreshGit(true)
		}
		return
	}
	a.notify("no file on this line", a.th.Fg3)
}

func (a *App) toggleFold(w *Window) {
	if a.openWidget(w) {
		return
	}
	if !w.Buf.Toggle(a.ed.line(w).Block) {
		a.notify("no fold here", a.th.Fg3)
	}
}

// escape leaves Visual.
// interrupt is <C-c>, Vim's interrupt key: in Normal it stops the turn of
// the agent in the window or on the list's row; in Visual it only leaves
// Visual. Insert does not reach it, so a <C-c> typed to leave Insert, or
// twice, stops nothing.
func (a *App) interrupt() {
	if a.ed.mode == modeVisual {
		a.ed.escape()
		return
	}
	switch a.ed.cur.Buf.Kind {
	case buffers.KindChat:
		a.stopTurn(a.ed.cur.Buf.Session)
	case buffers.KindSessions:
		a.stopTurn(a.ed.line(a.ed.cur).Item)
	}
}

// stopTurn stops a session's running turn. The chat says it was interrupted,
// so only a failure shows here.
func (a *App) stopTurn(name string) {
	if a.srv.workspace == "" || name == "" {
		return
	}
	if !a.srv.sessions[name].Allows(protocol.CanStop) {
		a.notify(name+" has no turn running", a.th.Fg3)
		return
	}
	if err := a.srv.stopTurn(name); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
}

func (a *App) closeCur(force bool) {
	if e := diffOf(a.ed.cur); e != nil && a.diffWins[e] == a.ed.cur {
		a.closeDiff(e)
		return
	}
	if e := a.ed.cur.Buf.Edit(); e != nil {
		// Warn before unsaved edits go out of sight.
		if e.Dirty && !force && !a.shownElsewhere(a.ed.cur) {
			a.notify("no write since the last change · :w saves, :q! drops it", a.th.Wait)
			return
		}
		a.closeDiff(e)
	}
	to, vert := a.ed.root.closeWindow(a.ed.cur)
	if to == nil {
		a.quitAll(force)
		return
	}
	a.ed.equalAlways(vert)
	a.ed.cur = to
}

// quitAll quits, unless a file has unsaved changes and force is not set.
// The server runs on, so no turn stops.
func (a *App) quitAll(force bool) {
	for _, b := range a.bufs {
		if e := b.Edit(); e != nil && e.Dirty && !force {
			a.notify("unsaved changes in "+e.Name+" · :w saves, :qa! drops them", a.th.Wait)
			return
		}
	}
	a.quit = true
}

// shownElsewhere reports whether another window shows w's buffer.
func (a *App) shownElsewhere(w *Window) bool {
	for _, o := range a.ed.root.windows() {
		if o != w && o.Buf == w.Buf {
			return true
		}
	}
	return false
}

// cycleSession shows the next or previous session in the current window.
func (a *App) cycleSession(d int) {
	names := a.srv.listOrder()
	if len(names) == 0 || a.srv.workspace == "" {
		return
	}
	i := 0
	if a.ed.cur.Buf.Kind == buffers.KindChat {
		for j, n := range names {
			if n == a.ed.cur.Buf.Session {
				i = j
			}
		}
	}
	a.ed.cur.show(a.chat(names[(i+d%len(names)+len(names))%len(names)]))
}

func (a *App) enter() {
	// <CR> on the prompt sends it, as in Insert.
	if a.ed.cur.inPrompt {
		a.send()
		return
	}
	if a.ed.cur.Buf.Edit() != nil {
		a.ed.move(a.ed.cur, 1)
		return
	}
	l := a.ed.line(a.ed.cur)
	if a.openMarkdownAt(l) {
		return
	}
	switch a.ed.cur.Buf.Kind {
	case buffers.KindGit, buffers.KindReview:
		a.openPathAt()
	case buffers.KindSessions:
		switch l.Item {
		case "":
		case resolvedRow:
			a.showResolved = !a.showResolved
			a.renderSessions()
		default:
			a.showSession(l.Item)
		}
	default:
		if a.enterUILine(l) || a.openWidget(a.ed.cur) {
			return
		}
		if id, ok := strings.CutPrefix(l.Item, buffers.ToolRow); ok {
			a.openTool(id)
			return
		}
		if id, ok := strings.CutPrefix(l.Item, buffers.AgentRow); ok {
			a.openSubagent(id)
			return
		}
		if strings.HasPrefix(l.Item, buffers.QueuedRow) {
			if err := a.srv.SendNow(a.ed.cur.Buf.Workspace, a.ed.cur.Buf.Session, ""); err != nil {
				a.notify(err.Error(), a.th.Alert)
			}
			return
		}
		a.ed.cur.Buf.Toggle(l.Block)
	}
}

// splitFromList opens the session under the cursor of the sessions list in the
// split on the right (<C-v>) or above (<C-x>), as in a picker.
func (a *App) splitFromList(vert bool) {
	if a.ed.cur.Buf.Kind != buffers.KindSessions {
		return
	}
	l := a.ed.line(a.ed.cur)
	switch {
	case l.Item == "" || l.Item == resolvedRow:
	default:
		a.splitSession(l.Item, vert)
	}
}

// --- insert ---

func (a *App) send() {
	b := a.ed.cur.Buf
	p := b.Prompt()
	text, images := withImages(strings.TrimSpace(p.Text()), p.Images)
	if text == "" && len(images) == 0 {
		return
	}
	var terminal protocol.TerminalCommand
	if text == "/model" && len(images) == 0 {
		a.pickModel(b)
	} else {
		var err error
		terminal, err = a.srv.SendFromTerminal(b.Workspace, b.Session, text, images...)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
	}
	if len(images) > 0 {
		p.Sent(text, images)
	}
	p.Clear()
	a.closeWidgets(a.ed.cur)
	if a.ed.cur.inPrompt {
		a.ed.cur.Cur, a.ed.cur.Col = 0, styled.Width(a.th.Marker())
	}
	a.ed.cur.Follow = true
	if len(terminal.Args) > 0 {
		a.asideAt(terminal.Dir, terminal.Args...)
	}
}

// --- permissions ---

// answer replies to the permission request of the session in focus, or of the
// first window on screen that has one.
func (a *App) answer(d protocol.Decision, msg string) {
	name := ""
	for _, w := range append([]*Window{a.ed.cur}, a.ed.root.windows()...) {
		if v := a.srv.sessions[w.Buf.Session]; w.Buf.Kind == buffers.KindChat && v.Permission != nil {
			name = w.Buf.Session
			break
		}
	}
	if name == "" {
		a.notify("no permission request in this window", a.th.Fg3)
		return
	}
	v := a.srv.sessions[name]
	if d == protocol.Always && !v.Allows(protocol.CanAlways) {
		a.notify("this call takes no always; :allow allows it once", a.th.Fg3)
		return
	}
	if err := a.srv.Answer(a.srv.workspace, name, v.Permission.ID, d, msg); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.notify(string(d)+" · "+v.Permission.Tool+" · "+name, a.th.Done)
}

// ctrlV opens a split from the sessions list, as in a picker; elsewhere it is
// block Visual.
func (a *App) ctrlV() {
	if a.ed.cur.Buf.Kind == buffers.KindSessions {
		a.splitFromList(true)
		return
	}
	a.ed.visual(vBlock)
}
