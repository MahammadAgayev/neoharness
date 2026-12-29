package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/options"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// cmdline is the bottom line in Command-line mode, for `:` commands and `/`
// searches.
type cmdline struct {
	lineInput
	prefix  rune
	history map[rune][]string
	hidx    int
	// Tab completion: the candidates for the word being completed, and
	// which one is showing.
	comp     []string
	compIdx  int
	compHead string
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
		if len(c.text) == 0 {
			a.mode = modeNormal
			if a.inc != nil {
				a.incRestore()
			}
			return
		}
		c.key(k, 0, false)
	case "<Up>", "<Down>":
		h := c.history[c.prefix]
		if k == "<Up>" {
			c.hidx = max(c.hidx-1, 0)
		} else {
			c.hidx = min(c.hidx+1, len(h))
		}
		c.set("")
		if c.hidx < len(h) {
			c.set(h[c.hidx])
		}
	case "<Tab>", "<S-Tab>":
		if c.prefix == ':' {
			a.complete(k == "<Tab>")
		}
	default:
		c.key(k, ev.Rune(), ev.Key() == tcell.KeyRune)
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
		command := ""
		if len(fields) > 0 {
			command = strings.TrimSuffix(fields[0], "!")
		}
		if argIdx > 0 && (command == "e" || command == "edit") {
			start := strings.Index(before, fields[0]) + len(fields[0])
			word = strings.TrimLeft(before[start:], " \t")
			c.compHead = before[:len(before)-len(word)]
			pool = a.completeFile(word)
		} else if argIdx == 0 {
			pool = exNames()
			for _, commands := range []map[string]string{a.plugins.Commands, a.plugins.Views} {
				for name := range commands {
					if !slices.Contains(pool, name) {
						pool = append(pool, name)
					}
				}
			}
		} else {
			switch fields[0] {
			case "setlocal":
				for _, o := range options.All {
					values := o.Hints
					if o.Agent {
						for _, v := range a.workspaces {
							if v.Name == a.workspace {
								values = v.AgentNames
							}
						}
					}
					for _, n := range values {
						pool = append(pool, o.Name+"="+n)
					}
					pool = append(pool, o.Name+"&")
				}
			case "diff":
				pool = a.diffArgsComplete()
			case "comments":
				if pool = []string{"send"}; argIdx > 1 {
					pool = a.listOrder()
				}
			case "resolve", "reopen":
				for _, n := range a.listOrder() {
					if (a.sessions[n].State == protocol.StateResolved) == (fields[0] == "reopen") {
						pool = append(pool, n)
					}
				}
			default:
				pool = a.listOrder()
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
	lines := w.displayLines(a.textWidth(w), a.th, a.spin)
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
		row("<C-u>  <C-w>", "delete to the start of the line, a word back (in Insert, on the : line, in a picker)"),
		row("<C-b>  <C-e>", "to the start, the end of the : line or a picker's query"),
		row("p  <C-r>\"", "put the last yank in the prompt; <C-r>\" in Insert"),
		row("<Esc>  j  G", "the cursor goes into the prompt; x dw cc u . r work on it"),
		row("<Esc>  q", "close the recap above the prompt; it comes back only with a newer recap"),
		row("/  @", "complete a command, a session in any project (#), or a local file (in Insert)"),
		row("", "select another project's session to quote its latest reply in your draft"),
		row("<C-n> <C-p>  <Tab>", "next / previous completion, take it"),
		row("<Esc>", "back to Normal"),
		{},
		sec("move"),
		row("j k  gg G  <C-d> <C-u>", "lines, ends, half pages"),
		row("h l  w b e  0 $", "within a line"),
		row("f F t T  ; ,  %", "to a character in the line, again, back; matching bracket"),
		row("]m [m", "next / previous message, or heading in a Markdown file"),
		row("gO", "outline: pick a heading, or a message in a chat"),
		row("ma  'a  `a  ''", "set a mark, go to its line, its place, back"),
		row("/ ? n N", "search down, up, again, back; matches light up as you type, <Esc> goes back"),
		row("za  <leader>e", "open or close tool calls, subagents, session messages, or the todo list above the prompt"),
		row("<CR>", "on a tool call: its diff, or what it printed; on a subagent: its brief, tool calls and text; <C-o> goes back"),
		row(":diff turn", "what the turn under the cursor and its subagents changed, by file"),
		row(":Git  :G  :Git blame <file>", "fugitive in your Neovim, on the project; :q comes back"),
		row(":diff  <leader>g", "the project's work tree, a line per file; :diff! refreshes the current diff"),
		row("s u -  X", "in :diff: stage, unstage, toggle, discard a file, a hunk or the Visual lines"),
		row("=  >  <", "in :diff: toggle, show, hide a file's diff inline; on a section's heading, each file's"),
		row("cc ca", "in :diff: commit, amend"),
		row(":diff <rev>  a..b  a...b", "one commit, a range; read-only"),
		row(":diff @  <branch>  #123", "a branch against its parent in the stack; a pull request, with gh; :diff! reads it again"),
		row("]p [p  :stack  gx", "in :diff: up and down the stack; pick from it; the pull request in the browser"),
		row("ga  :comment <text>", "in :diff: a review comment; ga takes the hunk or the Visual lines; X on it drops it"),
		row(":comments send [session]", "the comments not sent yet, to a session as one message; with no name, pick it"),
		row(":comments  :comments!", "every comment and how far it is; drop them all"),
		row("<CR>  gf", "in :diff: the file at that line in $VISUAL or $EDITOR; read-only at the head of a range not checked out"),
		row("]c [c  gf", "in a diff: next / previous change; the file in $VISUAL or $EDITOR at that line"),
		row("v V  y  yy  <leader>y", "select and yank to the clipboard"),
		row("<C-v>", "select a block of columns; c types on each line (not in the sessions list)"),
		row("v then iw a( i\" ip", "select a word, brackets, quotes, a paragraph"),
		row("qa … q  @a  @@", "record a macro, play it, play the last one again"),
		{},
		sec("windows and buffers"),
		row("<Tab>  <C-w>w", "next window"),
		row("<C-w>h j k l  <C-h>…", "window in a direction"),
		row("<C-w>v  <C-w>s", "split vertically / horizontally"),
		row("<C-w>c  <C-w>o  <C-w>=  :only", "close, only, equal sizes"),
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
		row("<leader>pg", "search every transcript"),
		row("<leader>s", "sessions list: goes to it, or opens it in a new column on the right; <CR> opens a session in its place, and <C-o> brings the list back"),
		row("<leader>a A x", "allow, allow always (what the card names), deny a permission"),
		{},
		sec("commands"),
		row("/model", "pick a model for this chat; type to filter, <CR> selects it for the next turn"),
		row("/goal  /automation", "in an OpenCode chat, open its terminal UI to manage goals and schedules"),
		row(":open <name>", "open a session in the project folder, and write its brief in its prompt"),
		row(":open <name> <brief>", "open a session that starts on the brief at once"),
		row(":resolve  :reopen [name]", "close or bring back this session, the row's, or the one named; your message brings it back too"),
		row(":stop [name]", "stop the running turn of this session, the row's, or the one named; it keeps its work, and the queue waits for you"),
		row(":allow :always :deny", "answer a permission (:deny <reason>)"),
		row(":b <name>  :ls", "switch buffer"),
		row(":vsplit :split [name]", "split with a buffer"),
		row(":sessions", "sessions pane, as <leader>s"),
		row(":sessions all", "every project and its sessions, read-only, as neoharness ls"),
		row(":messages  <leader>nh", "what the command line said, and what waited for you"),
		row(":server restart", "restart the server on this neoharness; after an update it does so on its own once no turn runs"),
		row(":image [file]", "put the clipboard's picture, or a file's, in the prompt as [image 1]; it goes with the message"),
		row(":recap", "show the current recap again"),
		row(":progress [name]", "ask how far the task is, using earlier estimates"),
		row(":reload", "reload init.lua and plugins now; a saved change loads by itself in about 2 s"),
		row("ui.widget{ place, render }", "in a plugin: rows for above_prompt, session_row, statusline or view"),
		row(":do <action> [k=v]", "run an action, as neoharness do from the shell; neoharness actions lists them"),
		row(":cost  :cost all", "what this project, or every project, cost: by day, session and model; <CR> opens a session"),
		row(":q  :qa", "close window, quit; the server and its turns run on"),
		row(":help", "this help, in a split above"),
		row(":q!  :qa!", "quit and drop unsaved file changes"),
		row("neoharness server stop", "in a shell: stop the turns and the server; also restart, status"),
		row("NEOHARNESS_LOG_LEVEL", "in the shell that starts or restarts the server: debug, info, warn or error (default)"),
		{},
		sec("config  ~/.neoharness/init.lua, after the built-in defaults.lua"),
		row("defaults.lua", "every default map, color and setting; copy a line to init.lua and edit it"),
		row("neoharness.o.leader", "the leader, <Space> by default; it moves the default maps"),
		row("neoharness.o.equalalways", "on: a split or a close makes the windows the same size"),
		row("neoharness.o.compactwarn", "past this context %, the status line says /compact; 0 never"),
		row("neoharness.o.chat_layout", "\"turns\", the default, puts one tool fold below the reply; \"chronological\" shows tools and text in order"),
		row("neoharness.bind / unbind", "a key to an action (ui.sessions), keys, an ex command or a function; { mode, args, remap }"),
		row("neoharness.action{}", "an action: name, title, args, run(ctx, args); it runs in the server"),
		row("neoharness.call / on", "run an action; on session.state, session.waiting, turn.done (in the server)"),
		row("neoharness.turn.context(fn)", "add text before the next agent message; fn(ctx) returns text or nil"),
		row("neoharness.ui.pick{}", "the picker over a list: title, items; neoharness.notify says text"),
		row("ui.*", "sessions sessions_all pick_session waits grep yank notify: actions in the TUI"),
		row("neoharness.hl", "a color: Fg Fg2 Fg3 Accent Wait Alert Run Done Peer Code …; ctermfg for 256 colors"),
		row("neoharness.cmd", "run a command"),
		row("require(\"neoharness\").setup", "server settings; agent = names an agent of require(\"neoharness.agents\").setup"),
		row("context_window", "agent setting: budget for ctx % and auto-compact; the status line warns if the model's window is smaller"),
		row("first_session = \"builder\"", "in the server setup: the session a new project starts with"),
		row("auto_compact = 90", "in the server setup: past this context %, a session compacts before its next turn; 0 never"),
		{},
		sec("edit a file"),
		row("i a o", "edit the source; Markdown shows as source unless a renderer is loaded"),
		row(":w", "save; show a diff if the file changed on disk"),
		row("<Esc>", "back to Normal; an unsaved change shows [+]"),
		row(":wq  :q!", "save and close, drop the changes and close"),
		row("<CR>", "in a list item, the next item (Insert)"),
		row(":w!  :e!", "overwrite the disk copy, reload from disk"),
		row(":e <path>", "open a text file (Tab completes); :w creates it if missing; :w! saves over a disk change"),
		row("gf / <CR>", "open a Markdown path"),
		row("neoharness.ui.open{ path, line }", "open a file from an action called by a key or command"),
		row("]c [c  do dp", "in a file diff: next / previous change, take a change from disk"),
		row(":diffoff  :q", "end the file diff (:q in the disk copy's window)"),
		row("x s r J  dd cc D C", "change in Normal"),
		row("d c y  w e b $ 0 iw aw j k G gg", "operators and motions; v V then d c y"),
		row("i( a[ i\" a` ib iB ip", "text objects after d c y: ci( da\" yap"),
		row("f t F T  %", "finds and brackets after d c y: dt, cf) d%"),
		row("p P  u <C-r>  .", "paste, undo, redo, repeat"),
		row("gx", "open the link under the cursor"),
	}
	// The :setlocal rows come from the options themselves, first under
	// commands.
	local := []helpLine{}
	for _, o := range options.All {
		v := "<agent>"
		if o.Hints != nil {
			v = o.Hints[0]
		}
		local = append(local, row(":setlocal "+o.Name+"="+v, o.Help))
	}
	local = append(local, row(":setlocal name& / name?", "back to the setup / show; no argument shows all"))
	at := slices.IndexFunc(lines, func(hl helpLine) bool { return hl.key == "" && hl.what == "commands" })
	lines = slices.Insert(lines, at+1, local...)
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
