// Package tui is the neoharness workspace: a terminal UI with Neovim's
// fundamentals. Every view is a buffer, buffers are shown in windows, windows
// split, and keys are modal: Normal to move and act, Insert to write to an
// agent, Command-line for `:` commands, and <Space> as the leader for
// pickers.
//
// The TUI holds no state the server does not also hold. It talks to the server
// only through serverapi, so it can be closed and reopened at any time.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/options"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Client is the part of serverapi the TUI uses. An interface so tests can drive
// the UI without a server.
type Client interface {
	Workspaces() ([]protocol.WorkspaceView, error)
	OpenFolder(dir string) (protocol.WorkspaceView, error)
	SetLocal(name, option, agent string) error
	Plugins() (protocol.PluginUI, error)
	Sessions(workspace string) ([]protocol.SessionView, error)
	OpenSession(workspace, name, brief string) error
	Events(workspace, session string, tail int) ([]protocol.Event, error)
	Tool(workspace, session, id string) (protocol.ToolResult, error)
	Choices(workspace, session string) (protocol.Choices, error)
	Completions(workspace, session, query string) (protocol.Completions, error)
	Info() (serverapi.Info, error)
	Send(workspace, session, text string, images ...[]byte) error
	SendFromTerminal(workspace, session, text string, images ...[]byte) (protocol.TerminalCommand, error)
	SendNow(workspace, session, text string, images ...[]byte) error
	Stop(workspace, session string) error
	TakeBack(workspace, session string) error
	Unqueue(workspace, session string, at time.Time) error
	Resolve(workspace, session string) error
	Delete(workspace, session string) error
	Reopen(workspace, session string) error
	Answer(workspace, session, id string, d protocol.Decision, msg string) error
	Waits() ([]protocol.Wait, error)
	Dismiss(workspace, session, id string) error
	Updates(ctx context.Context) (<-chan protocol.Update, error)
}

var _ Client = (*serverapi.Client)(nil)

type mode int

const (
	modeNormal mode = iota
	modeInsert
	modeVisual
	modeCommand
	modePicker
)

// Custom screen events.
type (
	evUpdate     struct{ u protocol.Update }
	evResync     struct{}
	evDisconnect struct{ stopped bool }
	// evTick is a timer from the frame scheduler, for the frame due at at.
	evTick       struct{ at time.Time }
	evKeyTimeout struct{ seq int }
	evComplete   struct {
		buf string
		c   protocol.Completions
		ok  bool
	}
	// evError is an error from work in the background.
	evError struct{ text string }
)

func (evUpdate) When() time.Time     { return time.Now() }
func (evResync) When() time.Time     { return time.Now() }
func (evDisconnect) When() time.Time { return time.Now() }
func (evTick) When() time.Time       { return time.Now() }
func (evKeyTimeout) When() time.Time { return time.Now() }
func (evComplete) When() time.Time   { return time.Now() }
func (evError) When() time.Time      { return time.Now() }

// keyMaps are the commands that keys run, by key sequence.
type keyMaps struct {
	binds map[string]func(int)
	// builtin are the Go bindings: Vim's keys.
	// baseBinds add defaults.lua's maps; a map that is not remap reaches
	// only those, and noremap counts such maps that run now.
	builtin   map[string]func(int)
	baseBinds map[string]func(int)
	noremap   int
	// ftBinds and ftBase are binds and baseBinds with each filetype's maps.
	ftBinds, ftBase map[string]map[string]func(int)
	// imaps are the Insert maps.
	imaps map[string]func(int)
}

// keyState is the command being typed, and the keys kept to type again.
type keyState struct {
	count   int
	pending []string
	// op is the operator that waits for what it works on, 0 when none does,
	// and opCount the count before it.
	op      byte
	opCount int
	pendSeq int
	// waiting takes the next character: what r f t m q and a text object name.
	waiting  func(r rune)
	waitKeys string // the keys typed before that character
	lastFind string
	// iheld and ikeys are the keys that wait for an Insert map, iflush is
	// set while they go in as typed.
	iheld  []*tcell.EventKey
	ikeys  []string
	iflush bool
	// rec holds the keys of the change being typed in a file's source;
	// lastChange the last finished one, for `.`.
	rec        []*tcell.EventKey
	recRev     int
	recEditor  *buffers.Editor
	lastChange []*tcell.EventKey
	replaying  bool
	noRepeat   bool
	// recordInto is the register q is recording; macros holds each one's keys.
	recordInto rune
	macros     map[rune][]*tcell.EventKey
	lastMacro  rune
	playing    int
}

// App is the whole UI.
type App struct {
	plugins pluginSet
	s       *canvas
	c       Client
	th      *styled.Theme
	// openURL runs the system opener on a URL; tests replace it.
	openURL func(command ...string) error
	// runTTY runs a program on the terminal and waits; tests replace it.
	runTTY func(dir string, command ...string) error

	root        *node
	cur         *Window
	bufs        map[string]*buffers.Buffer
	readHistory func(func() evHistory)

	// dir is the project's folder, which Run opens.
	dir        string
	workspaces []protocol.WorkspaceView
	workspace  string
	sessions   map[string]protocol.SessionView
	order      []string
	// stopping are the sessions the person stopped here, until their turn ends.
	stopping map[string]bool

	sessionsBuf *buffers.Buffer
	// pane is the window on the right that <leader>s opens. It shows the
	// sessions list, and the sessions opened from it.
	pane         *Window
	showResolved bool
	// lastChat is the chat window that had focus last: what the waits list
	// opens a session in, as Vim's quickfix opens in the previous window.
	lastChat    *Window
	messagesBuf *buffers.Buffer
	// diffWins are the windows beside a file in diff mode.
	diffWins map[*buffers.Editor]*Window
	messages []styled.Line

	mode mode
	maps keyMaps
	keys keyState
	// highlights are the groups init.lua made that the theme does not have.
	highlights map[string]tcell.Style
	// pluginsLoaded says the server's config was read. While the TUI starts,
	// its commands wait in startCmds until the project is open.
	pluginsLoaded bool
	starting      bool
	startCmds     []string
	cmd           *cmdline
	picker        *picker
	menu          *menu
	menuShut      buffers.Pos // the word whose menu <Esc> closed, or noPos
	// mouseDown is the left button's state, as the terminal sends a press
	// and a release; lastClick is the last press and clicks how many came on
	// one cell, for double and triple clicks.
	mouseDown              bool
	drag                   *mouseDrag
	lastClick              time.Time
	lastClickX, lastClickY int
	clicks                 int
	// now is the clock, for tests. lastKey is the last key and blurAt when
	// the terminal lost focus: how long the person was away.
	now     func() time.Time
	lastKey time.Time
	blurAt  time.Time
	// boardAt is the state each board row is grouped by: it lags the
	// session's while the person is on the board or the command line, so no
	// row moves under them. settleUntil is when a moved row's tint goes.
	boardAt     map[string]protocol.State
	settleUntil map[string]time.Time
	// waits is what waits for the person in this project, oldest first
	// (waits.go). waitAt is the key of the wait ]q went to last.
	waits  []protocol.Wait
	waitAt string
	// title is the terminal's title as set last.
	title string
	// rexOut writes to the terminal in a Rex tab, nil elsewhere; rexSent is
	// the report written last (rexstatus.go).
	rexOut  func([]byte)
	rexSent string
	// Unread completions in the current workspace, and the newest session.
	rexDone        int
	rexDoneSession string
	// block is the block that c in block Visual took out: Insert types on
	// its first line, and <Esc> writes the same text on the others.
	block *blockChange
	// confirm runs on y; any other key drops it.
	confirm func()
	comps   map[string]protocol.Completions
	// compBusy holds the buffers whose completions are being fetched.
	compBusy map[string]bool
	// The @ menu keeps a short-lived list of sessions in other projects.
	mentionSessions []sessionMention
	mentionRead     time.Time
	mentionBusy     bool
	search          string
	// searchBack says the last search was ?, so n goes up.
	searchBack bool
	// inc is the search being typed, as Vim's incsearch shows it.
	inc      *incsearch
	notice   string
	noticeSt tcell.Style
	offline  bool

	cursorX int
	cursorY int
	spin    int
	quit    bool
	// The frame scheduler (frames.go): after starts a timer that posts an
	// event; wakeAt is when the next timer is due; dirty says a server event
	// changed what shows since the last frame, at lastFrame; frames counts
	// them.
	after     func(time.Duration, tcell.Event)
	wakeAt    time.Time
	dirty     bool
	lastFrame time.Time
	frames    int
	pasting   bool
	server    Server
	// newer is this binary's version while the server runs another: the server
	// restarts on it once no turn runs.
	newer string
	// reg is the unnamed register: every yank and delete, in any window.
	// ctrlR is <C-r> in Insert waiting for the register it names.
	reg buffers.Register
	// copyLocal copies without the terminal's help; nil in tests and where
	// it cannot.
	copyLocal func(string) error
	ctrlR     bool
}

// Server is what the TUI does to the server process beyond its API.
type Server struct {
	// Start starts the server again when it stops answering.
	Start func() error
	// Restart stops the server and starts the one of this binary.
	Restart func() error
	// Version is the commit of the binary Restart starts; a server of another one
	// restarts on it. Not this process's own commit: after an update a TUI
	// still runs the old binary, and would restart the new server without end.
	Version func() string
}

// Run opens the project of a folder on a terminal and blocks until the user
// quits.
func Run(c Client, srv Server, dir string) error {
	s, err := newScreen()
	if err != nil {
		return err
	}
	if err := s.Init(); err != nil {
		return err
	}
	defer s.Fini()
	// Grapheme cluster mode (2027): the terminal measures emoji and joined
	// characters as one cluster, as uniseg does here, so columns line up. A
	// terminal without it ignores the request. tcell does not send it.
	if tty, ok := s.Tty(); ok {
		_, _ = tty.Write([]byte("\x1b[?2027h"))
		defer func() { _, _ = tty.Write([]byte("\x1b[?2027l")) }()
	}
	s.EnablePaste()
	// Clicks, the wheel and drags. The terminal still selects text with
	// Shift (or Option) held.
	s.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
	// Focus tells when the person comes back.
	s.EnableFocus()
	a := newApp(s, c)
	if tty, ok := s.Tty(); ok && inRex() {
		a.rexOut = func(b []byte) { _, _ = tty.Write(b) }
		// The report must not outlive the TUI.
		defer a.rexOut([]byte("\x1b]7501;state=idle:app=neoharness\x1b\\"))
	}
	a.server = srv
	a.copyLocal = localCopy()
	a.dir = dir
	a.starting = true
	a.openProject()
	a.loadPlugins(false)
	a.starting = false
	a.runStartCommands(a.startCmds)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.listen(ctx)
	a.loop()
	return nil
}

func newApp(s tcell.Screen, c Client) *App {
	a := &App{
		s:           newCanvas(s),
		c:           c,
		th:          styled.NewTheme(s.Colors()),
		openURL:     func(command ...string) error { return exec.Command(command[0], command[1:]...).Start() },
		runTTY:      runTTY,
		bufs:        map[string]*buffers.Buffer{},
		sessions:    map[string]protocol.SessionView{},
		comps:       map[string]protocol.Completions{},
		compBusy:    map[string]bool{},
		menuShut:    noPos,
		now:         time.Now,
		boardAt:     map[string]protocol.State{},
		settleUntil: map[string]time.Time{},
		diffWins:    map[*buffers.Editor]*Window{},
	}
	a.after = func(d time.Duration, ev tcell.Event) {
		time.AfterFunc(d, func() { _ = a.s.PostEvent(ev) })
	}
	a.readHistory = func(read func() evHistory) {
		go func() { a.s.PostEventWait(read()) }()
	}
	a.messagesBuf = buffers.New("neoharness://messages", buffers.KindMessages, nil)
	a.messagesBuf.SetLines([]styled.Line{{Prefix: []styled.Span{{Text: " ", Style: a.th.Fg}}, Spans: []styled.Span{{Text: "no messages yet", Style: a.th.Fg3}}}})
	a.bufs[a.messagesBuf.Name] = a.messagesBuf
	a.cmd = &cmdline{}
	a.maps.builtin = a.normalBindings()
	a.buildMaps()
	a.loadWorkspaces()
	a.loadWaits()
	// Until the project opens, the messages say why it did not.
	a.cur = newWindow(a.messagesBuf)
	a.root = leaf(a.cur, 1)
	return a
}

func (a *App) loop() {
	a.draw()
	for !a.quit {
		urgent := a.take(a.s.PollEvent())
		// Drain whatever else is queued before drawing again, so a burst of
		// server events costs one frame, not one each.
		for !a.quit && a.s.HasPendingEvent() {
			urgent = a.take(a.s.PollEvent()) || urgent
		}
		a.frame(urgent)
	}
}

func (a *App) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case evReload:
		if ev.err != nil {
			a.notify(ev.err.Error(), a.th.Alert)
		}
	case evPluginReply:
		a.receivePluginReply(ev)
	case nil:
		a.quit = true
	case *tcell.EventKey:
		a.key(ev)
	case *tcell.EventMouse:
		a.mouse(ev)
	case *evDragScroll:
		a.dragScroll(ev.d)
	case *tcell.EventPaste:
		a.pasting = ev.Start()
		if !a.pasting && a.mode == modeInsert && a.cur.Buf.Edit() != nil {
			a.toWindow(a.cur)
			a.settle(a.cur)
		}
	case *tcell.EventFocus:
		a.focus(ev.Focused)
	case *tcell.EventResize:
		a.s.Sync()
	case evUpdate:
		a.apply(ev.u)
		a.dirty = true
	case evResync:
		if a.offline {
			a.notify("reconnected to the server", a.th.Run)
		}
		a.offline = false
		if a.workspace == "" {
			a.openProject()
		} else {
			a.resync()
		}
		a.checkVersion()
	case evDisconnect:
		if !a.offline {
			a.offline = true
			if ev.stopped {
				a.notify("the server stopped; neoharness server start brings it back", a.th.Alert)
			} else {
				a.notify("lost the server; reconnecting…", a.th.Alert)
			}
		}
	case evError:
		a.notify(ev.text, a.th.Alert)
	case evHistory:
		if a.setHistory(ev) && a.picker != nil && a.picker.grep {
			a.picker.refreshGrep()
		}
	case evTick:
		if ev.at.Equal(a.wakeAt) {
			if ev.at.Truncate(fileCheckEvery).Equal(ev.at) {
				a.checkFiles()
			}
			a.wakeAt, a.dirty = time.Time{}, true
		}
	case evKeyTimeout:
		if ev.seq == a.keys.pendSeq && len(a.keys.ikeys) > 0 {
			a.flushInsert(true)
		} else if ev.seq == a.keys.pendSeq && len(a.keys.pending) > 0 {
			a.flushPending()
		}
	case evModelChoices:
		a.showModelChoices(ev)
	case evComplete:
		delete(a.compBusy, ev.buf)
		if !ev.ok {
			break
		}
		a.comps[ev.buf] = ev.c
		if a.mode == modeInsert && a.cur.Buf.Name == ev.buf {
			a.updateMenu()
		}
	case evMentionSessions:
		a.mentionBusy = false
		if ev.err != nil {
			break
		}
		a.mentionSessions = ev.sessions
		if a.mode == modeInsert {
			a.updateMenu()
		}
	}
}

// listen streams server updates into the event loop, reconnecting forever. A
// server that was stopped on purpose is not started again: `server stop` would
// mean nothing while a TUI is open.
//
// It waits when the event queue is full: a dropped update would leave a hole
// in a chat. The server ends the stream of a TUI that stays behind too long,
// and the TUI then reads the state again.
func (a *App) listen(ctx context.Context) {
	stopped := false
	for ctx.Err() == nil {
		ch, err := a.c.Updates(ctx)
		if err != nil {
			a.s.PostEventWait(evDisconnect{stopped})
			if a.server.Start != nil && !stopped {
				_ = a.server.Start()
			}
			time.Sleep(time.Second)
			continue
		}
		stopped = false
		a.s.PostEventWait(evResync{})
		for u := range ch {
			if u.Kind == protocol.UpdateStopped {
				stopped = true
				continue
			}
			a.s.PostEventWait(evUpdate{u})
		}
		a.s.PostEventWait(evDisconnect{stopped})
		time.Sleep(500 * time.Millisecond)
	}
}

// noProject says why a command does nothing before the project opened.
const noProject = "no project is open · :messages says why"

// --- state from the server ---

func (a *App) loadWorkspaces() {
	ps, err := a.c.Workspaces()
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.workspaces = ps
}

// openProject opens the project of a.dir.
func (a *App) openProject() {
	v, err := a.c.OpenFolder(a.dir)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.loadWorkspaces()
	a.enterWorkspace(v.Name)
}

// resync reloads everything after a (re)connect, keeping windows on the
// buffers they showed.
func (a *App) resync() {
	old := a.workspaces
	a.loadWorkspaces()
	a.followRename(old)
	a.loadWaits()
	if a.workspace == "" {
		return
	}
	vs, err := a.c.Sessions(a.workspace)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.loadPlugins(false)
	a.sessions = map[string]protocol.SessionView{}
	a.order = nil
	for _, b := range a.bufs {
		if b.Kind == buffers.KindChat {
			b.Chat().DropHistory()
		}
	}
	for _, v := range vs {
		a.sessions[v.Name] = v
		a.order = append(a.order, v.Name)
		a.setChatView(a.chat(v.Name), v)
	}
	a.renderSessions()
}

// followRename keeps the open project when a new server gave it another
// name, as its first start with path names does. The windows and drafts stay.
func (a *App) followRename(old []protocol.WorkspaceView) {
	named := func(p protocol.WorkspaceView) bool { return p.Name == a.workspace }
	was := slices.IndexFunc(old, named)
	if was < 0 || slices.ContainsFunc(a.workspaces, named) {
		return
	}
	now := slices.IndexFunc(a.workspaces, func(p protocol.WorkspaceView) bool {
		return p.Pin == old[was].Pin && p.CreatedAt.Equal(old[was].CreatedAt)
	})
	if now < 0 {
		return
	}
	from, to := a.workspace, a.workspaces[now].Name
	a.workspace = to
	bufs := map[string]*buffers.Buffer{}
	for name, b := range a.bufs {
		if rest, ok := strings.CutPrefix(name, buffers.ChatName(from, "")); ok {
			name = buffers.ChatName(to, rest)
			b.Name = name
		}
		if b.Workspace == from {
			b.Workspace = to
		}
		bufs[name] = b
	}
	a.bufs = bufs
}

// label is the name to show for a workspace.
func (a *App) label(workspace string) string {
	for _, p := range a.workspaces {
		if p.Name == workspace {
			return p.Shown()
		}
	}
	return workspace
}

func (a *App) apply(u protocol.Update) {
	switch u.Kind {
	case protocol.UpdateWorkspace:
		if u.Summary == nil {
			return
		}
		i := slices.IndexFunc(a.workspaces, func(p protocol.WorkspaceView) bool { return p.Name == u.Workspace })
		if i < 0 {
			a.workspaces = append(a.workspaces, *u.Summary)
		} else {
			a.workspaces[i] = *u.Summary
		}
		a.restartWhenIdle()
	case protocol.UpdateWaits:
		a.setWaits(u.Waits)
	case protocol.UpdateDelta:
		// The text lands in the buffer now and shows on the next frame, so a
		// fast stream costs at most the frame budget.
		if u.Workspace == a.workspace && u.Session != "" {
			a.chat(u.Session).Chat().SetStream(u.Text)
		}
	case protocol.UpdateSession:
		if u.View != nil && u.Workspace == a.workspace {
			a.onView(*u.View)
		}
	case protocol.UpdatePlugins:
		if u.Plugins != nil {
			a.setPlugins(*u.Plugins)
			a.runStartCommands(u.Plugins.Cmds)
		}
	case protocol.UpdateWidgets:
		if v, ok := a.sessions[u.Session]; ok && u.Workspace == a.workspace {
			v.Widgets = u.Widgets
			a.sessions[u.Session] = v
			a.renderSessions()
		}
	case protocol.UpdateNotice:
		if u.Workspace == a.workspace {
			st := a.th.Fg3
			if u.Alert {
				st = a.th.Alert
			}
			a.notify(u.Text, st)
		}
	case protocol.UpdateEvent:
		if u.Event == nil || u.Workspace != a.workspace {
			return
		}
		a.chat(u.Session).Chat().AddLiveEvent(*u.Event)
		if a.rexOut != nil && !a.blurAt.IsZero() && u.Event.Kind == protocol.EventTurnEnd && u.Event.Parent == "" {
			a.rexDone++
			a.rexDoneSession = u.Session
		}
		switch {
		case u.Event.Parent != "":
			a.refreshSubagent(u.Session, u.Event.Parent)
		case u.Event.Kind == protocol.EventSubagent:
			a.refreshSubagent(u.Session, u.Event.ID)
		}
	case protocol.UpdateDeleted:
		if u.Workspace == a.workspace {
			a.dropSession(u.Session)
		}
	}
}

// dropSession forgets a deleted session. Windows that showed it show the
// session that moved last instead.
func (a *App) dropSession(name string) {
	if _, ok := a.sessions[name]; !ok {
		return
	}
	delete(a.sessions, name)
	a.order = slices.DeleteFunc(a.order, func(n string) bool { return n == name })
	b := a.chat(name)
	delete(a.bufs, b.Name)
	delete(a.comps, b.Name)
	for _, w := range a.root.windows() {
		if w.Buf == b {
			w.show(a.lastBuf())
		}
		w.forget(b)
	}
	a.renderSessions()
	a.notify(name+" deleted", a.th.Fg3)
}

// setLocal runs :setlocal in the open workspace, as Vim does: name=agent
// sets an option, name& goes back to the config, and name or name? shows
// it. No argument shows them all.
func (a *App) setLocal(args []string) {
	i := slices.IndexFunc(a.workspaces, func(p protocol.WorkspaceView) bool { return p.Name == a.workspace })
	if i < 0 {
		return
	}
	v := a.workspaces[i]
	if len(args) == 0 {
		for _, o := range options.All {
			args = append(args, o.Name)
		}
	}
	var shown, set []string
	for _, w := range args {
		name, agentName, assign := strings.Cut(w, "=")
		if reset := strings.HasSuffix(w, "&"); reset {
			name, agentName, assign = strings.TrimSuffix(w, "&"), "", true
		}
		if !assign {
			name = strings.TrimSuffix(name, "?")
			val, ok := options.Value(v, name)
			if !ok {
				_, err := options.Named(name)
				a.notify(err.Error(), a.th.Alert)
				return
			}
			shown = append(shown, name+"="+val)
			continue
		}
		if err := a.c.SetLocal(a.workspace, name, agentName); err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		set = append(set, w)
	}
	switch {
	case len(shown) > 0:
		a.notify(strings.Join(shown, "  "), a.th.Fg)
	case len(set) > 0:
		a.notify(a.label(a.workspace)+": "+strings.Join(set, " "), a.th.Done)
	}
}

// askDelete asks before deleting a session: it cannot be undone.
func (a *App) askDelete(name string) {
	a.notice, a.noticeSt = "delete "+name+" and its transcript? y/n", a.th.Wait
	a.confirm = func() {
		if err := a.c.Delete(a.workspace, name); err != nil {
			a.notify(err.Error(), a.th.Alert)
		}
	}
}

func (a *App) onView(v protocol.SessionView) {
	old, had := a.sessions[v.Name]
	a.sessions[v.Name] = v
	if !had {
		a.order = append(a.order, v.Name)
	}
	a.setChatView(a.chat(v.Name), v)
	// A turn that ended may have reported the session's first command list.
	if had && old.State == protocol.StateRunning && v.State != protocol.StateRunning {
		if b := a.chat(v.Name); a.mode == modeInsert && a.cur.Buf == b {
			a.fetchCompletions(b, "")
		}
	}
	// A stopped turn sends no turn end, so its tool calls would spin forever.
	if v.State == protocol.StateIdle || v.State == protocol.StateBackground || v.State == protocol.StateResolved || v.State == protocol.StateFailed || v.Waiting == "paused" {
		a.chat(v.Name).Chat().Stopped()
	}
	a.renderSessions()
}

func (a *App) focusedOn(session string) bool {
	return a.cur != nil && a.cur.Buf.Kind == buffers.KindChat && a.cur.Buf.Session == session
}

func (a *App) setChatView(b *buffers.Buffer, v protocol.SessionView) {
	b.Chat().SetPending(v.Pending)
	b.Chat().SetWorking(v.State == protocol.StateRunning)
	b.Chat().SetSubagents(v.Subagents)
}

// chat returns the chat buffer of a session in the open workspace, creating it.
func (a *App) chat(session string) *buffers.Buffer {
	name := buffers.ChatName(a.workspace, session)
	if b, ok := a.bufs[name]; ok {
		return b
	}
	b := buffers.NewChat(a.workspace, session)
	b.Chat().Redraw(a.useTurnLayout())
	a.bufs[name] = b
	return b
}

// --- screens ---

// enterWorkspace opens a project: one window, on the session that moved last.
func (a *App) enterWorkspace(name string) {
	if a.workspace != name {
		a.rexDone, a.rexDoneSession = 0, ""
		if a.picker != nil && a.picker.plugin != nil {
			a.closePicker()
		}
	}
	a.workspace = name
	a.sessionsBuf = buffers.New("neoharness://"+name+"/:sessions", buffers.KindSessions, &buffers.Scratch{})
	a.bufs[a.sessionsBuf.Name] = a.sessionsBuf
	a.resync()

	a.pane = nil
	a.cur = newWindow(a.lastBuf())
	a.root = leaf(a.cur, 1)
	a.mode = modeNormal
}

// lastSession is the open session that moved last, or else the last resolved
// one; empty when the project has none.
func (a *App) lastSession() string {
	better := func(v, than protocol.SessionView) bool {
		if r, s := v.State == protocol.StateResolved, than.State == protocol.StateResolved; r != s {
			return s
		}
		return v.Since.After(than.Since)
	}
	last := ""
	for _, n := range a.order {
		if last == "" || better(a.sessions[n], a.sessions[last]) {
			last = n
		}
	}
	return last
}

// lastBuf is the chat of lastSession, or the list when there is no session.
func (a *App) lastBuf() *buffers.Buffer {
	if n := a.lastSession(); n != "" {
		return a.chat(n)
	}
	return a.sessionsBuf
}

func (a *App) windowOf(session string) *Window {
	for _, w := range a.root.windows() {
		if w.Buf.Kind == buffers.KindChat && w.Buf.Session == session {
			return w
		}
	}
	return nil
}

func (a *App) knownSession(name string) bool {
	if a.workspace == "" {
		return false
	}
	if _, ok := a.sessions[name]; !ok {
		a.notify("no session "+name, a.th.Alert)
		return false
	}
	return true
}

// toPane shows a buffer in the sessions pane on the right and focuses it. If
// the pane was closed, it opens again at full height.
func (a *App) toPane(b *buffers.Buffer) {
	switch {
	case a.pane == nil:
		a.pane = newWindow(b)
	case a.paneOnRight():
		a.pane.show(b)
		a.cur = a.pane
		return
	default:
		// Splits moved it; it goes back to a full-height column on the right.
		if a.root.find(a.pane) != nil {
			a.root.closeWindow(a.pane)
		}
		a.pane.show(b)
	}
	a.root.weight = 1
	a.root = split(true, a.root, leaf(a.pane, 1))
	a.equalAlways(true)
	a.cur = a.pane
}

// paneOnRight reports whether the pane is the rightmost column at full
// height, or the only window.
func (a *App) paneOnRight() bool {
	if a.root.win == a.pane {
		return true
	}
	return a.root.vert && a.root.kids[len(a.root.kids)-1].win == a.pane
}

// showList opens the sessions list in the pane.
func (a *App) showList() {
	if a.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	for _, w := range a.root.windows() {
		if w.Buf == a.sessionsBuf {
			a.cur = w
			return
		}
	}
	// The list gets a column of its own, as a file tree does, so it never
	// takes the place of a session you read.
	if a.pane != nil && a.pane.Buf != a.sessionsBuf {
		a.pane = nil
	}
	a.toPane(a.sessionsBuf)
	a.cur.Follow = false
}

// paneSession opens a session in the pane.
func (a *App) paneSession(name string) {
	if a.knownSession(name) {
		a.toPane(a.chat(name))
	}
}

// splitSession opens a session in a new split of the current window: right
// of it (vert) or above it.
func (a *App) splitSession(name string, vert bool) {
	if a.knownSession(name) {
		a.splitCur(vert, a.chat(name))
	}
}

// showSession focuses the window that shows a session, or shows the session in
// the current window, as :b does.
func (a *App) showSession(name string) {
	if !a.knownSession(name) {
		return
	}
	if w := a.windowOf(name); w != nil {
		a.cur = w
		return
	}
	a.cur.show(a.chat(name))
}

// leaveList says the session opens in a.cur: from the board it does, the
// session takes the list's place, and <C-o> brings the list back.
func (a *App) leaveList() bool {
	return a.cur.Buf.Kind == buffers.KindSessions
}

// showBuf shows a buffer in a window. A file's cursor is its place in
// the source, so the window takes it from there.
func (a *App) showBuf(w *Window, b *buffers.Buffer) {
	w.show(b)
	if b.Edit() != nil {
		a.toWindow(w)
	}
}

// mdRefLink finds reference links, [label][id] and [label][], and refURL
// the definitions they point to, [id]: url.
var (
	mdRefLink = regexp.MustCompile(`\[([^\]]+)\]\[([^\]]*)\]`)
	refURL    = regexp.MustCompile(`^ {0,3}\[([^\]]+)\]:\s*<?([^\s>]+)`)
)

// refURLs are a Markdown file's reference definitions by their lower-case id.
func refURLs(src [][]rune) map[string]string {
	out := map[string]string{}
	for _, l := range src {
		if m := refURL.FindStringSubmatch(string(l)); m != nil {
			out[strings.ToLower(m[1])] = m[2]
		}
	}
	return out
}

// refTarget is the URL of a reference link match in s, or "".
func refTarget(s string, m []int, refs map[string]string) string {
	id := s[m[4]:m[5]]
	if id == "" {
		id = s[m[2]:m[3]]
	}
	return refs[strings.ToLower(id)]
}

// linkAt is the URL of the link under the window's cursor, or "". The text
// shows no URL, so it comes from the source line, matched by the link
// style, which carries it.
func (a *App) linkAt(w *Window) string {
	l := a.line(w)
	col := w.Col - l.PrefixWidth()
	var under styled.Span
	for _, sp := range l.Spans {
		if col < styled.Width(sp.Text) {
			under = sp
			break
		}
		col -= styled.Width(sp.Text)
	}
	src := l.Text()
	b := w.Buf
	switch {
	case b.Edit() != nil && l.Src > 0:
		src = string(b.Edit().Src[l.Src-1])
		// A raw line shows the link itself: the one around the cursor.
		if b.Edit().IsRaw(l.Src - 1) {
			off := len(string([]rune(src)[:a.posAt(w, w.Cur, w.Col).Off]))
			for _, m := range buffers.Link.FindAllStringSubmatchIndex(src, -1) {
				if off < m[0] || off >= m[1] {
					continue
				}
				if m[6] >= 0 {
					return src[m[6]:m[7]]
				}
				return src[m[4]:m[5]]
			}
			for _, m := range mdRefLink.FindAllStringSubmatchIndex(src, -1) {
				if off >= m[0] && off < m[1] {
					return refTarget(src, m, refURLs(b.Edit().Src))
				}
			}
			return ""
		}
	case b.Chat() != nil && b.Chat().Source(l.Block) != "":
		src = b.Chat().Source(l.Block)
	}
	var urls, labels []string
	for _, m := range buffers.Link.FindAllStringSubmatch(src, -1) {
		if m[3] != "" {
			m[1], m[2] = m[3], m[3]
		}
		if styled.LinkStyle(a.th, m[2]) == under.Style {
			return m[2]
		}
		urls, labels = append(urls, m[2]), append(labels, m[1])
	}

	for i, label := range labels {
		if t := strings.TrimSpace(under.Text); t != "" && strings.Contains(label, t) {
			return urls[i]
		}
	}
	if len(urls) == 1 {
		return urls[0]
	}
	return ""
}

// openLink is gx: the link under the cursor opens in the browser.
func (a *App) openLink() {
	url := a.linkAt(a.cur)
	if url == "" {
		a.notify("no link under the cursor", a.th.Fg3)
		return
	}
	open := []string{"xdg-open"}
	switch {
	case os.Getenv("TERM_PROGRAM") == "rex":
		// Rex opens it on the computer the person sits at, which may not be
		// this one.
		open = []string{"rex", "open"}
	case runtime.GOOS == "darwin":
		open = []string{"open"}
	case runtime.GOOS == "windows":
		open = []string{"explorer"}
	}
	if err := a.openURL(append(open, url)...); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.notify("opened "+url, a.th.Fg2)
}

// --- rendering lists ---

// wakeLabel says when an idle session wakes, if it asked to be woken. A
// passed time says nothing: the server clears it when the wake-up comes.
func wakeLabel(v protocol.SessionView) string {
	if v.State != protocol.StateIdle || !v.WakeAt.After(time.Now()) {
		return ""
	}
	return "wakes at " + v.WakeAt.Local().Format("15:04")
}

// resolvedRow is the Item of the row that folds the resolved sessions. A
// session name cannot hold a NUL.
const resolvedRow = "\x00resolved"

func (a *App) renderSessions() {
	if a.sessionsBuf == nil {
		return
	}
	th := a.th
	names := a.listOrder()
	nameW := 0
	for _, n := range names {
		nameW = max(nameW, styled.Width(n))
	}
	shown := map[string]bool{}
	if a.root != nil {
		for _, w := range a.root.windows() {
			if w.Buf.Kind == buffers.KindChat {
				shown[w.Buf.Session] = true
			}
		}
	}
	now := a.now()
	tint := func(n string) bool { return now.Before(a.settleUntil[n]) }
	boardW := 0
	if w := a.boardWin(); w != nil {
		boardW = a.textWidth(w)
	}
	rows := func(n string) []styled.Line {
		v := a.sessions[n]
		nameSt, info := th.Fg2, ""
		if shown[n] {
			nameSt = th.Fg.Bold(true)
		}
		if v.State == protocol.StateResolved {
			nameSt = th.Fg3
		}
		info = wakeLabel(v)
		if v.State == protocol.StateBackground {
			info = styled.ViewLabel(v)
		}
		if v.Queued > 0 {
			info = strings.TrimSpace(fmt.Sprintf("+%d queued  %s", v.Queued, info))
		}
		spans := []styled.Span{
			{Text: a.glyph(v.State) + " ", Style: th.State(v.State)},
			{Text: pad(n, nameW+2), Style: nameSt},
			{Text: info, Style: th.Fg3},
		}
		if !v.Since.IsZero() {
			// One column of the row's width is its prefix, one stays blank
			// at the edge.
			t := ago(now.Sub(v.Since))
			used := 0
			for _, s := range spans {
				used += styled.Width(s.Text)
			}
			spans = append(spans, styled.Span{Text: strings.Repeat(" ", max(boardW-1-used-styled.Width(t), 1)) + t, Style: th.Fg3})
		}
		out := []styled.Line{{
			Prefix: []styled.Span{{Text: " ", Style: th.Fg}},
			Spans:  spans,
			Item:   n,
			Tint:   tint(n),
		}}
		// What a waiting session needs, to read without opening it.
		var need []styled.Span
		if v.State == protocol.StateWaiting {
			switch {
			case v.Permission != nil:
				need = []styled.Span{{Text: "permission · " + v.Permission.Tool, Style: th.Wait}, {Text: "  " + styled.Flatten(v.Permission.Detail), Style: th.Fg}}
			case v.Waiting == "paused":
				need = []styled.Span{{Text: "paused", Style: th.Wait}, {Text: "  write to continue", Style: th.Fg3}}
			}
		}
		if need != nil {
			out = append(out, styled.Line{Prefix: []styled.Span{{Text: "   ", Style: th.Fg}}, Spans: need, Item: n, Tint: tint(n)})
		}
		for _, w := range widgetsAt("session_row", v) {
			if row := a.widgetLine(w.Rows[0], v, true); len(row.Spans) != 0 {
				out = append(out, styled.Line{Prefix: []styled.Span{{Text: "   ", Style: th.Fg}}, Spans: row.Spans, Item: n, Tint: tint(n)})
			}
		}
		return out
	}
	row := func(n string) styled.Line { return rows(n)[0] }
	// A row changes group only when the person is not on the board or the
	// command line; then it settles with a tint.
	hold := a.mode == modeCommand || a.cur != nil && a.cur.Buf.Kind == buffers.KindSessions
	group := func(s protocol.State) protocol.State {
		if s == "" {
			return protocol.StateIdle
		}
		return s
	}
	groups := map[protocol.State][]string{}
	for _, n := range names {
		s := a.sessions[n].State
		was, ok := a.boardAt[n]
		switch {
		case !ok || group(was) == group(s):
			a.boardAt[n] = s
		case !hold:
			a.boardAt[n] = s
			a.settleUntil[n] = now.Add(settle)
		}
		groups[group(a.boardAt[n])] = append(groups[group(a.boardAt[n])], n)
	}
	var lines []styled.Line
	for _, s := range []protocol.State{protocol.StateWaiting, protocol.StateFailed, protocol.StateRunning, protocol.StateBackground, protocol.StateIdle} {
		if len(groups[s]) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, styled.Line{})
		}
		lines = append(lines, styled.Line{Prefix: []styled.Span{{Text: " ", Style: th.Fg}}, Spans: []styled.Span{{Text: fmt.Sprintf("%s · %d", styled.StateLabel(s), len(groups[s])), Style: th.Fg3}}})
		for _, n := range groups[s] {
			lines = append(lines, rows(n)...)
		}
	}
	if done := groups[protocol.StateResolved]; len(done) > 0 {
		fold := "▸"
		if a.showResolved {
			fold = "▾"
		}
		if len(lines) > 0 {
			lines = append(lines, styled.Line{})
		}
		lines = append(lines, styled.Line{
			Prefix: []styled.Span{{Text: " ", Style: th.Fg}},
			Spans:  []styled.Span{{Text: fmt.Sprintf("%s %d resolved", fold, len(done)), Style: th.Fg3}},
			Item:   resolvedRow,
		})
		if a.showResolved {
			for _, n := range done {
				lines = append(lines, row(n))
			}
		}
	}
	if len(lines) == 0 {
		lines = []styled.Line{{Prefix: []styled.Span{{Text: " ", Style: th.Fg}}, Spans: []styled.Span{{Text: "no sessions yet", Style: th.Fg3}}}}
	}
	a.sessionsBuf.SetLines(lines)
}

// boardWin is the window that shows the board, nil when it is closed.
func (a *App) boardWin() *Window {
	if a.root == nil {
		return nil
	}
	for _, w := range a.root.windows() {
		if w.Buf.Kind == buffers.KindSessions {
			return w
		}
	}
	return nil
}

// settle is how long a board row that changed group keeps its tint.
const settle = 1500 * time.Millisecond

// hover shows the last reply of the session on the cursor's board row, as
// Vim's K shows what is under the cursor.
func (a *App) hover() {
	n := a.line(a.cur).Item
	v, ok := a.sessions[n]
	if a.cur.Buf.Kind != buffers.KindSessions || !ok {
		return
	}
	if v.Reply == "" {
		a.notify(n+": no reply yet", a.th.Fg3)
		return
	}
	a.notify(n+": "+styled.Flatten(v.Reply), a.th.Fg2)
}

// listOrder is the sessions in display order: open ones by age, resolved last.
func (a *App) listOrder() []string {
	var open, done []string
	for _, n := range a.order {
		if a.sessions[n].State == protocol.StateResolved {
			done = append(done, n)
		} else {
			open = append(open, n)
		}
	}
	return append(open, done...)
}

// --- notices ---

func (a *App) notify(text string, st tcell.Style) {
	a.notice, a.noticeSt = text, st
	a.logMessage(text, st)
}

// logMessage adds a line to :messages without showing it on the bottom line.
func (a *App) logMessage(text string, st tcell.Style) {
	a.messages = append(a.messages, styled.Line{
		Prefix: []styled.Span{{Text: " " + time.Now().Format("15:04:05") + "  ", Style: a.th.Fg3}},
		Spans:  []styled.Span{{Text: text, Style: st}},
	})
	a.messagesBuf.SetLines(a.messages)
}

func pad(s string, n int) string {
	if w := styled.Width(s); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

// keyAfterAway reports the first key after a long pause, for a
// terminal that sends no focus events: tmux may report focus once and
// never again. It says whether the key brought the person back.
func (a *App) keyAfterAway() bool {
	now := a.now()
	away := now.Sub(a.lastKey)
	back := !a.lastKey.IsZero() && away >= 2*time.Minute
	if !a.lastKey.IsZero() && away >= time.Second {
		a.cameBack(away)
	}
	a.lastKey = now
	return back
}

// focus is the terminal gaining or losing focus.
func (a *App) focus(in bool) {
	if !in {
		a.blurAt = a.now()
		return
	}
	if away := a.now().Sub(a.blurAt); !a.blurAt.IsZero() {
		a.cameBack(away)
	}
	// The person is here now; their next key is not a second return.
	a.rexDone, a.rexDoneSession = 0, ""
	a.blurAt, a.lastKey = time.Time{}, a.now()
}

func (a *App) cameBack(away time.Duration) {
	if away >= 2*time.Minute {
		a.waitAt = ""
	}
	if a.plugins.Back && a.workspace != "" {
		a.callPlugin(serverapi.Call{Kind: "event", Name: "ui.back", Project: a.workspace, Args: map[string]any{"away": away.Seconds()}}, 0)
	}
}
