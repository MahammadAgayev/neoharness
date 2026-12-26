package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// cmdline is the bottom line in Command-line mode, for `:` commands and `/`
// searches.
type cmdline struct {
	prefix  rune
	text    []rune
	cur     int
	history map[rune][]string
	hidx    int
	// Tab completion: the candidates for the word being completed, and
	// which one is showing.
	comp     []string
	compIdx  int
	compHead string
}

var commands = []string{
	"allow", "always", "artifacts", "b", "buffer", "cn", "coordinator", "copen", "cp", "deny", "diff", "diffoff", "do", "Git", "edit", "help", "image", "ls", "messages", "note", "notes",
	"only", "open", "page", "q", "qa", "quit", "recap", "reopen", "resolve", "cost", "sessions", "send", "server", "setlocal", "split", "stack", "stop", "todo",
	"vsplit", "waits", "wq",
}

func (a *App) startCmd(prefix rune) {
	if a.cmd.history == nil {
		a.cmd.history = map[rune][]string{}
	}
	a.cmd.prefix = prefix
	a.notice = ""
	a.cmd.text, a.cmd.cur = nil, 0
	a.cmd.hidx = len(a.cmd.history[prefix])
	a.cmd.comp = nil
	a.mode = modeCommand
	a.inc = nil
	if (prefix == '/' || prefix == '?') && a.cur != nil {
		a.inc = &incsearch{w: a.cur, top: a.cur.Top, cur: a.cur.Cur, col: a.cur.Col, follow: a.cur.Follow}
		if e := a.cur.Buf.Edit; e != nil {
			a.inc.shown, a.inc.shownTo = e.shown, e.shownTo
		}
	}
}

// incsearch is where the window was when a search started, so <Esc> goes
// back, and the pattern typed so far, which the window highlights.
type incsearch struct {
	w              *Window
	top, cur, col  int
	follow         bool
	shown, shownTo int
	re             *regexp.Regexp
}

func (a *App) incRestore() {
	s := a.inc
	s.w.Top, s.w.Cur, s.w.Col, s.w.Follow = s.top, s.cur, s.col, s.follow
	if e := s.w.Buf.Edit; e != nil {
		e.shown, e.shownTo = s.shown, s.shownTo
		a.fromWindow(s.w)
	}
}

// incSearch moves the window to the first match of what is typed so far.
func (a *App) incSearch() {
	s := a.inc
	a.incRestore()
	q := string(a.cmd.text)
	s.re = nil
	if q == "" {
		return
	}
	d := 1
	if a.cmd.prefix == '?' {
		d = -1
	}
	if a.seek(q, d, false) {
		s.re = vimPattern(q, strings.ToLower(q) == q)
	}
}

func (a *App) cmdKey(k string, ev *tcell.EventKey) {
	c := a.cmd
	if k != "<Tab>" && k != "<S-Tab>" {
		c.comp = nil
	}
	if a.inc != nil {
		defer func() {
			switch {
			case a.mode != modeCommand:
				a.inc = nil
			case a.inc != nil:
				a.incSearch()
			}
		}()
	}
	switch k {
	case "<Esc>", "<C-c>":
		a.mode = modeNormal
		if a.inc != nil {
			a.incRestore()
		}
	case "<CR>":
		line := strings.TrimSpace(string(c.text))
		a.mode = modeNormal
		// The search starts again from where it started, so n counts right.
		if a.inc != nil {
			a.incRestore()
		}
		if line == "" {
			return
		}
		h := c.history[c.prefix]
		c.history[c.prefix] = append(slices.DeleteFunc(h, func(s string) bool { return s == line }), line)
		if c.prefix == '/' || c.prefix == '?' {
			a.search, a.searchBack = line, c.prefix == '?'
			a.findNext(a.searchDir())
			return
		}
		a.exec(line)
	case "<BS>":
		if c.cur == 0 {
			if len(c.text) == 0 {
				a.mode = modeNormal
				if a.inc != nil {
					a.incRestore()
				}
			}
			return
		}
		c.text = append(c.text[:c.cur-1], c.text[c.cur:]...)
		c.cur--
	case "<Left>":
		c.cur = max(c.cur-1, 0)
	case "<Right>":
		c.cur = min(c.cur+1, len(c.text))
	case "<Home>", "<C-b>":
		c.cur = 0
	case "<End>", "<C-e>":
		c.cur = len(c.text)
	case "<C-u>":
		c.text, c.cur = append([]rune{}, c.text[c.cur:]...), 0
	case "<C-w>":
		i := c.cur
		for i > 0 && unicode.IsSpace(c.text[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(c.text[i-1]) {
			i--
		}
		c.text = append(c.text[:i], c.text[c.cur:]...)
		c.cur = i
	case "<Up>", "<Down>":
		h := c.history[c.prefix]
		if k == "<Up>" {
			c.hidx = max(c.hidx-1, 0)
		} else {
			c.hidx = min(c.hidx+1, len(h))
		}
		if c.hidx < len(h) {
			c.text = []rune(h[c.hidx])
		} else {
			c.text = nil
		}
		c.cur = len(c.text)
	case "<Tab>", "<S-Tab>":
		if c.prefix == ':' {
			a.complete(k == "<Tab>")
		}
	default:
		if ev.Key() == tcell.KeyRune {
			c.text = append(c.text[:c.cur], append([]rune{ev.Rune()}, c.text[c.cur:]...)...)
			c.cur++
		} else if k == "<Space>" {
			c.text = append(c.text[:c.cur], append([]rune{' '}, c.text[c.cur:]...)...)
			c.cur++
		}
	}
}

// complete cycles through candidates for the word before the cursor: a
// command name for the first word, else a session name.
func (a *App) complete(forward bool) {
	c := a.cmd
	if c.comp == nil {
		before := string(c.text[:c.cur])
		fields := strings.Fields(before)
		word := ""
		if len(fields) > 0 && !strings.HasSuffix(before, " ") {
			word = fields[len(fields)-1]
		}
		c.compHead = before[:len(before)-len(word)]
		argIdx := len(fields)
		if word != "" {
			argIdx--
		}
		var pool []string
		if argIdx == 0 {
			pool = commands
		} else {
			switch fields[0] {
			case "setlocal":
				for _, o := range localOptions {
					values := []string{"compact", "ask", "off"}
					if o == "auto_compact" {
						values = []string{"90", "0"}
					} else if o == "textwidth" {
						values = []string{"0", "90"}
					} else if o != "reopen_compact" {
						values = nil
						for _, v := range a.workspaces {
							if v.Name == a.workspace {
								values = v.AgentNames
							}
						}
					}
					for _, n := range values {
						pool = append(pool, o+"="+n)
					}
					pool = append(pool, o+"&")
				}
			case "diff":
				pool = a.diffArgsComplete()
			case "resolve", "reopen":
				for _, n := range a.listOrder() {
					if (a.sessions[n].State == model.StateResolved) == (fields[0] == "reopen") {
						pool = append(pool, n)
					}
				}
			default:
				pool = a.allSessions()
			}
		}
		for _, p := range pool {
			if strings.HasPrefix(p, word) {
				c.comp = append(c.comp, p)
			}
		}
		if len(c.comp) == 0 {
			c.comp = nil
			return
		}
		c.compIdx = -1
	}
	if forward {
		c.compIdx = (c.compIdx + 1) % len(c.comp)
	} else {
		c.compIdx = (c.compIdx - 1 + len(c.comp)) % len(c.comp)
	}
	rest := string(c.text[c.cur:])
	c.text = []rune(c.compHead + c.comp[c.compIdx] + rest)
	c.cur = len([]rune(c.compHead + c.comp[c.compIdx]))
	// With one candidate there is nothing to cycle, so the next <Tab> starts
	// again from the new text: a folder then completes one level deeper.
	if len(c.comp) == 1 {
		c.comp = nil
	}
}

// exec runs a `:` command.
func (a *App) exec(line string) {
	fields := strings.Fields(line)
	cmd, args := fields[0], fields[1:]
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	// The session a command acts on when none is named.
	target := func() string {
		if n := arg(0); n != "" {
			return n
		}
		if a.cur.Buf.Kind == KindChat {
			return a.cur.Buf.Session
		}
		if a.cur.Buf.Kind == KindSessions {
			return a.line(a.cur).Item
		}
		return ""
	}
	needWorkspace := func() bool {
		if a.workspace == "" {
			a.notify(noProject, a.th.Fg3)
			return false
		}
		return true
	}

	edit := a.cur.Buf.Edit
	switch cmd {
	case "q", "quit", "close":
		a.closeCur(false)
	case "q!", "quit!":
		if edit != nil && edit.Dirty {
			a.dropEdit()
		}
		a.closeCur(true)
	case "e", "edit":
		switch {
		case edit == nil:
			a.notify("only an artifact can be edited", a.th.Fg3)
		case edit.Dirty:
			a.notify("no write since the last change · :w saves, :e! drops it", a.th.Wait)
		default:
			a.dropEdit()
		}
	case "e!", "edit!":
		if edit != nil {
			a.dropEdit()
		}
	case "diff", "diff!":
		switch {
		case arg(0) == "turn":
			a.showTurnDiff()
		case needWorkspace():
			if cmd == "diff!" {
				a.dropStack()
			}
			a.openGitDiff(arg(0))
		}
	case "note":
		a.addNote(strings.Join(args, " "))
	case "notes", "notes!":
		a.showNotes(cmd == "notes!")
	case "send":
		if needWorkspace() {
			a.sendNotes(arg(0))
		}
	case "stack":
		if needWorkspace() {
			a.pickStack()
		}

	case "Git", "G":
		a.git(strings.Join(args, " "))
	case "diffoff", "diffo":
		if e := diffOf(a.cur); e != nil {
			a.closeDiff(e)
		}
	case "w", "write", "w!", "write!":
		if edit == nil {
			a.notify("nothing to write here", a.th.Fg3)
			return
		}
		a.saveEdit(strings.HasSuffix(cmd, "!"))
	case "page":
		a.newPage(edit, arg(0))
	case "wq", "x", "xit":
		switch {
		case edit == nil:
			a.notify("nothing to write here", a.th.Fg3)
		case a.saveEdit(false):
			a.closeCur(false)
		}
	case "qa", "qall", "quitall":
		a.quitAll(false)
	case "qa!", "qall!", "quitall!":
		a.quitAll(true)
	case "only", "on":
		a.only()
	case "sessions":
		if arg(0) == "all" {
			a.showAllSessions()
			return
		}
		if !needWorkspace() {
			return
		}
		a.showList()
	case "setlocal":
		if needWorkspace() {
			a.setLocal(args)
		}
	case "open":
		if !needWorkspace() {
			return
		}
		if arg(0) == "" {
			a.notify("usage: :open <name> [message]", a.th.Fg3)
			return
		}
		brief := strings.Join(args[1:], " ")
		if err := a.c.OpenSession(a.workspace, arg(0), brief); err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		// The view arrives over the update stream; make the session known now
		// so it can be shown at once.
		if _, ok := a.sessions[arg(0)]; !ok {
			a.sessions[arg(0)] = model.SessionView{Name: arg(0), Role: model.RoleSession, State: model.StateIdle}
			a.order = append(a.order, arg(0))
			a.renderSessions()
		}
		if a.leaveList() || a.pane == nil {
			a.showSession(arg(0))
		} else {
			a.paneSession(arg(0))
		}
		if brief == "" {
			a.insert('i')
		}
	case "coordinator":
		a.goCoordinator()
	case "resolve":
		if !needWorkspace() {
			return
		}
		if err := a.c.Resolve(a.workspace, target()); err != nil {
			a.notify(err.Error(), a.th.Alert)
		}
	case "reopen":
		if !needWorkspace() {
			return
		}
		if err := a.c.Reopen(a.workspace, target()); err != nil {
			a.notify(err.Error(), a.th.Alert)
		}
	case "stop":
		if needWorkspace() {
			a.stopTurn(target())
		}
	case "b", "buffer", "buf":
		if arg(0) == "" {
			a.pickBuffers()
			return
		}
		if b := a.findBuffer(arg(0)); b != nil {
			a.showBuf(a.cur, b)
		} else {
			a.notify("no buffer "+arg(0), a.th.Alert)
		}
	case "ls", "buffers":
		a.pickBuffers()
	case "cn", "cnext":
		a.nextWait(1)
	case "cp", "cprevious", "cN", "cNext":
		a.nextWait(-1)
	case "waits", "copen", "cope", "cw", "cwindow":
		a.openWaits()
	case "messages", "mes":
		a.cur.show(a.messagesBuf)
		a.cur.Follow = true
	case "cost":
		a.showCost(arg(0) == "all")
	case "do":
		a.doCmd(args)
	case "todo":
		if needWorkspace() {
			a.showTodo(arg(0))
		}
	case "recap":
		a.openRecap()
	case "image":
		a.attachImage(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), cmd)))
	case "server", "hub":
		if arg(0) != "restart" {
			a.notify("the server commands here: :server restart", a.th.Alert)
			break
		}
		a.askRestartServer()
	case "vsplit", "vs", "split", "sp":
		var b *Buffer
		if arg(0) != "" {
			if b = a.findBuffer(arg(0)); b == nil {
				a.notify("no buffer "+arg(0), a.th.Alert)
				return
			}
		}
		a.splitCur(cmd == "vsplit" || cmd == "vs", b)
	case "allow":
		a.answer(model.Allow, "")
	case "always":
		a.answer(model.Always, "")
	case "deny":
		a.answer(model.Deny, strings.Join(args, " "))
	case "artifacts":
		a.pickArtifacts()
	case "help", "h":
		a.showHelp()
	default:
		a.notify("not a command: "+cmd, a.th.Alert)
	}
}

// findBuffer resolves a name typed after :b — a session name, a full buffer
// name, or a unique substring of one.
func (a *App) findBuffer(name string) *Buffer {
	if a.workspace != "" {
		if _, ok := a.sessions[name]; ok {
			return a.chat(name)
		}
	}
	if b, ok := a.bufs[name]; ok {
		return b
	}
	var match *Buffer
	for n, b := range a.bufs {
		if strings.Contains(n, name) {
			if match != nil {
				return nil
			}
			match = b
		}
	}
	return match
}

// searchDir is the way n goes: down after /, up after ?.
func (a *App) searchDir() int {
	if a.searchBack {
		return -1
	}
	return 1
}

// findNext moves to the next match of the last search. Smart case: a query
// with an upper-case letter matches case exactly.
func (a *App) findNext(d int) {
	if a.search == "" {
		return
	}
	// A search writes over the last message, as in Vim.
	a.notice = ""
	a.seek(a.search, d, true)
}

// seek moves the cursor to the next match of q, and with report says which
// match it is, or that there is none.
func (a *App) seek(q string, d int, report bool) bool {
	w := a.cur
	re := vimPattern(q, strings.ToLower(q) == q)
	if e := w.Buf.Edit; e != nil {
		a.fromWindow(w)
		p, ok := e.find(re, d)
		if !ok {
			if report {
				a.notify("pattern not found: "+q, a.th.Alert)
			}
			return false
		}
		wrapped := d > 0 && (p.line < e.Line || p.line == e.Line && p.off <= e.Off) ||
			d < 0 && (p.line > e.Line || p.line == e.Line && p.off >= e.Off)
		rows := make([]string, len(e.Src))
		for i, l := range e.Src {
			rows[i] = string(l)
		}
		if report {
			a.searchCount(re, rows, p.line, len(string(e.Src[p.line][:p.off])), wrapped)
		}
		e.Line, e.Off, e.shown, e.shownTo = p.line, p.off, p.line, p.line
		a.toWindow(w)
		return true
	}
	lines := w.Buf.Lines(a.textWidth(w), a.th, a.spin)
	for step := 1; step <= len(lines); step++ {
		i := ((w.Cur+d*step)%len(lines) + len(lines)) % len(lines)
		text := lines[i].Text()
		// A match may go on in the next row of a wrapped line. A rendered
		// wrap drops the space at the break, the source keeps it.
		var joins []string
		if i+1 < len(lines) && lines[i+1].Text() != "" {
			next := lines[i+1].Text()
			joins = []string{text + next, text + " " + next}
		}
		for _, s := range append([]string{text}, joins...) {
			if m := re.FindStringIndex(s); m != nil && m[0] < len(text) {
				j := m[0]
				rows := make([]string, len(lines))
				for k, l := range lines {
					rows[k] = l.Text()
				}
				if report {
					a.searchCount(re, rows, i, j, d > 0 && i <= w.Cur || d < 0 && i >= w.Cur)
				}
				a.moveTo(w, i)
				w.Col = lines[i].prefixWidth() + width(text[:j])
				w.Follow = false
				return true
			}
		}
	}
	if report {
		a.notify("pattern not found: "+q, a.th.Alert)
	}
	return false
}

// searchCount shows the search with which match the cursor is on and how
// many there are, and W when it went past the end, as Neovim does when
// shortmess has no S: "/session  W [1/7]". at is the match's byte in its row.
func (a *App) searchCount(re *regexp.Regexp, rows []string, row, at int, wrapped bool) {
	n, total := 0, 0
	for i, r := range rows {
		for _, m := range re.FindAllStringIndex(r, -1) {
			total++
			if i < row || i == row && m[0] <= at {
				n++
			}
		}
	}
	// A match over a wrapped row's break is in no single row.
	n, total = max(n, 1), max(total, n, 1)
	dir, w := "/", ""
	if a.searchBack {
		dir = "?"
	}
	if wrapped {
		w = "W "
	}
	a.notify(fmt.Sprintf("%s%s  %s[%d/%d]", dir, a.search, w, n, total), a.th.Fg2)
}

// showHelp opens help in a split above, as Neovim's :help does, so :q
// closes it; a window that shows it already takes the focus.
func (a *App) showHelp() {
	b := a.helpBuf()
	for _, w := range a.root.windows() {
		if w.Buf == b {
			a.cur = w
			return
		}
	}
	a.splitCur(false, b)
	a.cur.Follow = false
}

func (a *App) helpBuf() *Buffer {
	if b, ok := a.bufs["neoharness://help"]; ok {
		return b
	}
	th := a.th
	// Key rows and headings wrap to the window; the other lines are fixed.
	type helpLine struct {
		key, what string
		l         Line
	}
	sec := func(s string) helpLine { return helpLine{what: s} }
	row := func(k, d string) helpLine { return helpLine{key: k, what: d} }
	lines := []helpLine{
		{},
		{l: Line{Prefix: []Span{{"  ", th.Fg}}, Spans: []Span{{"neoharness", th.Accent.Bold(true)}, {"  keys", th.Fg2}}}},
		{},
		sec("write"),
		row("i a o", "write to the session in this window"),
		row("<CR>", "send (in Insert)"),
		row("<CR>", "on a queued message: send it now, stopping the running turn"),
		row("u", "with an empty prompt: your last unanswered message back to the prompt; a queued one leaves the queue, a running turn stops and the message leaves the chat"),
		row("<C-c>  x  :stop", "stop the running turn of this chat, or of the session on the list's row; x on the transcript. <C-c> in Insert does nothing"),
		row("!<command>", "run it in the session's folder; the output goes with your next message"),
		row("<C-j>  <S-CR>", "new line (in Insert)"),
		row("p  <C-r>\"", "put the last yank in the prompt; <C-r>\" in Insert"),
		row("<Esc>  j  G", "the cursor goes into the prompt; x dw cc u . r work on it"),
		row("<Esc>  q", "close the recap above the prompt; it comes back only with a newer recap"),
		row("/  @", "complete a command, a session (#) or a file (in Insert)"),
		row("<C-n> <C-p>  <Tab>", "next / previous completion, take it"),
		row("<Esc>", "back to Normal"),
		{},
		sec("move"),
		row("j k  gg G  <C-d> <C-u>", "lines, ends, half pages"),
		row("h l  w b e  0 $", "within a line"),
		row("f F t T  ; ,  %", "to a character in the line, again, back; matching bracket"),
		row("]m [m", "next / previous message, or heading in an artifact"),
		row("gO", "outline: pick a heading, or a message in a chat"),
		row("ma  'a  `a  ''", "set a mark, go to its line, its place, back"),
		row("/ ? n N", "search down, up, again, back; matches light up as you type, <Esc> goes back"),
		row("za  <leader>e", "open or close a turn's tool calls, its subagents, a brief from the coordinator, or the todo list above the prompt"),
		row("<CR>", "on a tool call: its diff, or what it printed; on a subagent: its brief, tool calls and text; <C-o> goes back"),
		row(":diff turn", "what the turn under the cursor and its subagents changed, by file"),
		row(":Git  :G  :Git blame <file>", "fugitive in your Neovim, on the project; :q comes back"),
		row(":diff  <leader>g", "the project's work tree, a line per file; it follows what the sessions change"),
		row("s u -  X", "in :diff: stage, unstage, toggle, discard a file, a hunk or the Visual lines"),
		row("=  >  <", "in :diff: toggle, show, hide a file's diff inline; on a section's heading, each file's"),
		row("cc ca", "in :diff: commit, amend"),
		row(":diff <rev>  a..b  a...b", "one commit, a range; read-only"),
		row(":diff @  <branch>  #123", "a branch against its parent in the stack; a pull request, with gh; :diff! reads it again"),
		row("]p [p  :stack  gx", "in :diff: up and down the stack; pick from it; the pull request in the browser"),
		row("ga  :note <text>", "in :diff: a review note on the hunk or the Visual lines"),
		row(":send [session]  :notes  :notes!", "every note to a session as one message; show them; drop them"),
		row("<CR>  gf", "in :diff: the file at that line in $VISUAL or $EDITOR; read-only at the head of a range not checked out"),
		row("]c [c  gf", "in a diff: next / previous change; the file in $VISUAL or $EDITOR at that line"),
		row("<leader>T", "open or close the todo list above the prompt: what is done, what is in hand, what is next"),
		row("v V  y  yy  <leader>y", "select and yank to the clipboard"),
		row("<C-v>", "select a block of columns; c types on each line (not in the sessions list)"),
		row("v then iw a( i\" ip", "select a word, brackets, quotes, a paragraph"),
		row("qa … q  @a  @@", "record a macro, play it, play the last one again"),
		{},
		sec("windows and buffers"),
		row("<Tab>  <C-w>w", "next window"),
		row("<C-w>h j k l  <C-h>…", "window in a direction"),
		row("<C-w>v  <C-w>s", "split vertically / horizontally"),
		row("<C-w>c  <C-w>o  <C-w>=", "close, only, equal sizes"),
		row("]b [b  <C-^>", "next / previous session, alternate"),
		row("]q [q  :cn :cp", "next / previous wait in this project: a permission or a failure, oldest first"),
		row(":waits  :copen  <leader>pq", "what waits for you; <CR> goes to one, <C-d> dismisses a failure. The terminal title shows ◆ while something waits"),
		row("<C-o>", "back to the buffer the window showed before"),
		row("<CR>", "switch to the session (sessions list)"),
		row("K", "the last reply of the session on the row (sessions list)"),
		row("<C-v>  <C-x>", "session in a split on the right / above (pickers, sessions list)"),
		row("<C-d>", "delete the session, after y (pickers)"),
		{},
		sec("leader  <Space>"),
		row("<leader><leader>  <leader>pb", "pick a buffer"),
		row("<leader>ps", "pick a session; :reopen <Tab> offers the resolved ones"),
		row("<leader>pa", "pick an artifact; <CR> on a name in a chat opens it too"),
		row("<leader>pg", "search every transcript"),
		row("<leader>s", "sessions list: goes to it, or opens it in a new column on the right; <CR> opens a session in its place, and <C-o> brings the list back"),
		row("<leader>c  :coordinator", "the coordinator, which splits work into sessions and follows them; made the first time you ask for it"),
		row("<leader>a A x", "allow, allow always (what the card names), deny a permission"),
		{},
		sec("commands"),
		row(":setlocal coordinator=<agent>", "this project's coordinator runs that agent; sessions= for its sessions"),
		row(":setlocal reopen_compact=ask", "when the coordinator reopens a session past compactwarn: compact first, ask you, or off"),
		row(":setlocal auto_compact=90", "past this context %, a session compacts before its next turn; 0 never"),
		row(":setlocal textwidth=90", "the widest column of chats and artifacts, in characters; 0 the full width"),
		row(":setlocal sessions& / sessions?", "back to the config / show; no argument shows all"),
		row(":open <name>", "open a session in the project folder, and write its brief in its prompt"),
		row(":open <name> <brief>", "open a session that starts on the brief at once"),
		row(":resolve  :reopen [name]", "close or bring back this session, the row's, or the one named; your message or the coordinator's brings it back too"),
		row(":stop [name]", "stop the running turn of this session, the row's, or the one named; it keeps its work, and the queue waits for you"),
		row(":allow :always :deny", "answer a permission (:deny <reason>)"),
		row(":b <name>  :ls", "switch buffer"),
		row(":vsplit :split [name]", "split with a buffer"),
		row(":sessions", "sessions pane, as <leader>s"),
		row(":sessions all", "every project and its sessions, read-only, as neoharness ls"),
		row(":artifacts", "pick an artifact; <CR> on ◇ in a chat opens it too"),
		row(":messages  <leader>nh", "what the command line said, and what waited for you"),
		row(":server restart", "restart the server on this neoharness; after an update it does so on its own once no turn runs"),
		row(":image [file]", "put the clipboard's picture, or a file's, in the prompt as [image 1]; it goes with the message"),
		row(":recap", "show the recap of this chat again, even after you closed it"),
		row(":todo [name]", "the todo list this session, or another, keeps while it works; it follows the work, <C-o> goes back"),
		row(":do <action> [k=v]", "run an action, as neoharness do from the shell; neoharness actions lists them"),
		row(":cost  :cost all", "what this project, or every project, cost: by day, session and model; <CR> opens a session"),
		row(":q  :qa", "close window, quit; the server and its turns run on"),
		row(":q!  :qa!", "quit and drop unsaved artifact changes"),
		row("neoharness server stop", "in a shell: stop the turns and the server; also restart, status"),
		{},
		sec("config  ~/.neoharness/init.lua, after the built-in defaults.lua"),
		row("defaults.lua", "every default map, color and setting; copy a line to init.lua and edit it"),
		row("neoharness.o.leader", "the leader, <Space> by default; it moves the default maps"),
		row("neoharness.o.equalalways", "on: a split or a close makes the windows the same size"),
		row("neoharness.o.compactwarn", "past this context %, the status line says /compact; 0 never"),
		row("neoharness.bind / unbind", "a key to an action (ui.sessions), keys, an ex command or a function; { mode, args, remap }"),
		row("neoharness.action{}", "an action: name, title, args, run(ctx, args); where = \"tui\" runs it here, else in the server"),
		row("neoharness.call / on", "run an action; on session.state, session.waiting, turn.done, artifact.written (in the server)"),
		row("neoharness.ui.select", "the picker over a list; neoharness.notify says text"),
		row("ui.*", "sessions sessions_all pick_session waits grep coordinator todo yank notify: actions in the TUI"),
		row("neoharness.hl", "a color: Fg Fg2 Fg3 Accent Wait Alert Run Done Peer Code …; ctermfg for 256 colors"),
		row("neoharness.cmd", "run a command"),
		row("require(\"neoharness\").setup", "server settings; coordinator = and sessions = name agents of require(\"neoharness.agents\").setup"),
		row("auto_compact = 90", "in the server setup: past this context %, a session compacts before its next turn; 0 never"),
		{},
		sec("edit an artifact"),
		row("i a o", "write in the markdown; only the cursor's line shows raw"),
		row(":w", "save, merged with a newer version; the writer gets the diff"),
		row("<Esc>", "back to Normal, rendered; an unsaved change shows [+]"),
		row(":wq  :q!", "save and close, drop the changes and close"),
		row("<CR>", "in a list item, the next item (Insert)"),
		row(":w!  :e!", "save over a newer version, take the newer version"),
		row("]c [c  do dp", "after a :w that a newer version refused: next / previous change, take it"),
		row(":diffoff  :q", "end the diff (:q in the newer version's window)"),
		row("x s r J  dd cc D C", "change in Normal"),
		row("d c y  w e b $ 0 iw aw j k G gg", "operators and motions; v V then d c y"),
		row("i( a[ i\" a` ib iB ip", "text objects after d c y: ci( da\" yap"),
		row("f t F T  %", "finds and brackets after d c y: dt, cf) d%"),
		row("p P  u <C-r>  .", "paste, undo, redo, repeat"),
		row("gx  gf", "open the link, or the artifact named, under the cursor"),
		row(":page <name>", "make a page, unless it is there, and link it at the cursor"),
	}
	b := newBuffer("neoharness://help", KindHelp)
	for _, hl := range lines {
		if hl.what != "" {
			b.push(&block{kind: bKey, text: hl.key, text2: hl.what})
		} else if l := b.last(); l != nil && l.kind == bRaw {
			l.raw = append(l.raw, hl.l)
		} else {
			b.push(&block{kind: bRaw, raw: []Line{hl.l}})
		}
	}
	a.bufs[b.Name] = b
	return b
}
