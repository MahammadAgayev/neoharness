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
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	lua "github.com/yuin/gopher-lua"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
)

// Client is the part of serverapi the TUI uses. An interface so tests can drive
// the UI without a server.
type Client interface {
	Workspaces() ([]model.WorkspaceView, error)
	OpenFolder(dir string) (model.WorkspaceView, error)
	SetLocal(name, option, agent string) error
	Sessions(workspace string) ([]model.SessionView, error)
	Artifacts(workspace string) ([]model.Artifact, error)
	Artifact(workspace, name string) (model.Artifact, string, error)
	EditArtifact(workspace, name, text, baseText string, base int, force bool) (model.Artifact, string, error)
	OpenSession(workspace, name, brief string) error
	OpenCoordinator(workspace string) error
	Events(workspace, session string, tail int) ([]model.Event, error)
	Tool(workspace, session, id string) (model.ToolResult, error)
	Choices(workspace, session string) (model.Choices, error)
	Completions(workspace, session, query string) (model.Completions, error)
	Info() (serverapi.Info, error)
	Send(workspace, session, text string, images ...[]byte) error
	SendFromTerminal(workspace, session, text string, images ...[]byte) (model.TerminalCommand, error)
	SendNow(workspace, session, text string, images ...[]byte) error
	Stop(workspace, session string) error
	TakeBack(workspace, session string) error
	Unqueue(workspace, session string, at time.Time) error
	Resolve(workspace, session string) error
	Delete(workspace, session string) error
	Reopen(workspace, session string) error
	Answer(workspace, session, id string, d model.Decision, msg string) error
	Waits() ([]model.Wait, error)
	Dismiss(workspace, session, id string) error
	Updates(ctx context.Context) (<-chan model.Update, error)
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
	evUpdate     struct{ u model.Update }
	evResync     struct{}
	evDisconnect struct{ stopped bool }
	// evTick is a timer from the frame scheduler, for the frame due at at.
	evTick       struct{ at time.Time }
	evKeyTimeout struct{ seq int }
	evComplete   struct {
		buf string
		c   model.Completions
		ok  bool
	}
	// evError is an error from work in the background.
	evError  struct{ text string }
	evNotice struct{ workspace, text string }
)

func (evUpdate) When() time.Time     { return time.Now() }
func (evResync) When() time.Time     { return time.Now() }
func (evDisconnect) When() time.Time { return time.Now() }
func (evTick) When() time.Time       { return time.Now() }
func (evKeyTimeout) When() time.Time { return time.Now() }
func (evComplete) When() time.Time   { return time.Now() }
func (evError) When() time.Time      { return time.Now() }
func (evNotice) When() time.Time     { return time.Now() }

// App is the whole UI.
type App struct {
	plugins          *uiPlugins
	widgetGeneration uint64
	s                *canvas
	c                Client
	th               *Theme
	// openURL runs the system opener on a URL; tests replace it.
	openURL func(command ...string) error
	// runTTY runs a program on the terminal and waits; tests replace it.
	runTTY func(dir string, command ...string) error
	// gh runs the GitHub CLI; tests replace it.
	gh ghFunc
	// stack is the branches of the stack, once read; stackBusy is set while
	// it is read in the background.
	stack     []stackEntry
	stackBusy bool
	// stackRead says stack is read, even when empty; stackGen drops a read
	// that :diff! made old.
	stackRead bool
	stackGen  int

	root        *node
	cur         *Window
	bufs        map[string]*Buffer
	readHistory func(func() evHistory)

	// dir is the project's folder, which Run opens.
	dir        string
	workspaces []model.WorkspaceView
	workspace  string
	sessions   map[string]model.SessionView
	order      []string
	artifacts  []model.Artifact
	// stopping are the sessions the person stopped here, until their turn ends.
	stopping map[string]bool

	sessionsBuf *Buffer
	// pane is the window on the right that <leader>s opens. It shows the
	// sessions list, and the sessions opened from it.
	pane         *Window
	showResolved bool
	// lastChat is the chat window that had focus last: what the waits list
	// opens a session in, as Vim's quickfix opens in the previous window.
	lastChat    *Window
	messagesBuf *Buffer
	messages    []Line

	mode  mode
	binds map[string]func(int)
	// builtin are the Go bindings: Vim's keys and the <Plug> actions.
	// baseBinds add defaults.lua's maps; a map that is not remap reaches
	// only those, and noremap counts such maps that run now. lua is the
	// configs' state, which their maps call.
	builtin     map[string]func(int)
	baseBinds   map[string]func(int)
	noremap     int
	lua         *lua.LState
	defaultMaps []mapOp
	userMaps    []mapOp
	// ftBinds and ftBase are binds and baseBinds with each filetype's maps.
	ftBinds, ftBase map[string]map[string]func(int)
	cfgName         string
	cfgDefaults     bool
	cfgLoading      bool
	cfgCmds         []string
	// cfgGone are the settings it sets that no longer exist.
	cfgGone []string
	// cfgKeymap says it used neoharness.keymap, the old name of bind.
	cfgKeymap bool
	// tuiActions are init.lua's actions with where = "tui".
	tuiActions map[string]tuiAction
	highlights map[string]tcell.Style
	// imaps are the Insert maps; iheld and ikeys are the keys that wait for
	// one, iflush is set while they go in as typed.
	imaps    map[string]func(int)
	iheld    []*tcell.EventKey
	ikeys    []string
	iflush   bool
	pending  []string
	pendSeq  int
	count    int
	cmd      *cmdline
	picker   *picker
	menu     *menu
	menuShut int // the word whose menu <Esc> closed, or -1
	// mouseDown is the left button's state, as the terminal sends a press
	// and a release; lastClick is the last press, for double clicks.
	mouseDown              bool
	lastClick              time.Time
	lastClickX, lastClickY int
	// now is the clock, for tests. lastKey is the last key and blurAt when
	// the terminal lost focus: how long the person was away.
	now     func() time.Time
	lastKey time.Time
	blurAt  time.Time
	// boardAt is the state each board row is grouped by: it lags the
	// session's while the person is on the board or the command line, so no
	// row moves under them. settleUntil is when a moved row's tint goes.
	boardAt     map[string]model.State
	settleUntil map[string]time.Time
	// waits is what waits for the person in this project, oldest first
	// (waits.go). waitAt is the key of the wait ]q went to last.
	waits  []model.Wait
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
	// replacing is set by r: the next key replaces replaceN runes.
	replacing bool
	// finding is f F t T, after an operator if one came first: the next key
	// is the rune to find. lastFind is the last one, for ; and ,.
	finding, lastFind string
	findN             int
	// selecting is i or a typed in Visual: the next key is a text object.
	selecting string
	// block is the block that c in block Visual took out: Insert types on
	// its first line, and <Esc> writes the same text on the others.
	block *blockChange
	// marking is m, ' or `: the next key names the mark.
	marking  string
	replaceN int
	// rec holds the keys of the change being typed in an artifact's source;
	// lastChange the last finished one, for `.`.
	rec        []*tcell.EventKey
	recRev     int
	lastChange []*tcell.EventKey
	replaying  bool
	noRepeat   bool
	// macroKey is q or @ waiting for the register it names. recordInto is
	// the register q is recording; macros holds each register's keys.
	macroKey   string
	macroN     int
	recordInto rune
	macros     map[rune][]*tcell.EventKey
	lastMacro  rune
	playing    int
	// confirm runs on y; any other key drops it.
	confirm func()
	comps   map[string]model.Completions
	// compBusy holds the buffers whose completions are being fetched.
	compBusy map[string]bool
	search   string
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
	reg   register
	ctrlR bool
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
	// Clicks and the wheel, no drags: the terminal still selects text with
	// Shift (or Option) held.
	s.EnableMouse(tcell.MouseButtonEvents)
	// Focus tells when the person comes back.
	s.EnableFocus()
	a := newApp(s, c)
	if tty, ok := s.Tty(); ok && inRex() {
		a.rexOut = func(b []byte) { _, _ = tty.Write(b) }
		// The report must not outlive the TUI.
		defer a.rexOut([]byte("\x1b]7501;state=idle:app=neoharness\x1b\\"))
	}
	a.server = srv
	a.dir = dir
	a.openProject()
	a.loadConfig(filepath.Join(filepath.Dir(serverapi.SocketPath()), "init.lua"))
	defer func() {
		if a.plugins != nil {
			a.plugins.close()
		}
	}()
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
		th:          newTheme(s.Colors()),
		openURL:     func(command ...string) error { return exec.Command(command[0], command[1:]...).Start() },
		runTTY:      runTTY,
		gh:          runGh,
		bufs:        map[string]*Buffer{},
		sessions:    map[string]model.SessionView{},
		comps:       map[string]model.Completions{},
		compBusy:    map[string]bool{},
		menuShut:    -1,
		now:         time.Now,
		boardAt:     map[string]model.State{},
		settleUntil: map[string]time.Time{},
	}
	a.after = func(d time.Duration, ev tcell.Event) {
		time.AfterFunc(d, func() { _ = a.s.PostEvent(ev) })
	}
	a.readHistory = func(read func() evHistory) {
		go func() { a.s.PostEventWait(read()) }()
	}
	a.messagesBuf = newBuffer("neoharness://messages", KindMessages)
	a.messagesBuf.SetLines([]Line{{Prefix: []Span{{" ", a.th.Fg}}, Spans: []Span{{"no messages yet", a.th.Fg3}}}})
	a.bufs[a.messagesBuf.Name] = a.messagesBuf
	a.cmd = &cmdline{}
	a.builtin = a.normalBindings()
	a.runConfig(luaapi.Defaults, "defaults.lua", true)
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
		} else {
			a.reloadUI()
		}
	case evPluginFrame:
		a.receivePluginFrame(ev)
	case nil:
		a.quit = true
	case *tcell.EventKey:
		a.key(ev)
	case *tcell.EventMouse:
		a.mouse(ev)
	case *tcell.EventPaste:
		a.pasting = ev.Start()
		if !a.pasting && a.mode == modeInsert && a.cur.Buf.Edit != nil {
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
	case evStack:
		if ev.gen == a.stackGen {
			a.stackBusy = false
			if ev.err == nil {
				a.stack, a.stackRead = ev.stack, true
			}
		}
	case evGitStatus:
		if b := a.bufs[gitDiffName]; b != nil && ev.gen == b.git.gen {
			a.setGitStatus(b, ev.st, ev.err, true)
			a.dirty = true
		}
	case evHistory:
		if a.setHistory(ev) && a.picker != nil && a.picker.grep {
			a.picker.refreshGrep()
		}
	case evNotice:
		if ev.workspace == a.workspace && ev.text != "" {
			a.notify(ev.text, a.th.Fg3)
		}
	case evTick:
		if ev.at.Equal(a.wakeAt) {
			a.wakeAt, a.dirty = time.Time{}, true
		}
	case evKeyTimeout:
		if ev.seq == a.pendSeq && len(a.ikeys) > 0 {
			a.flushInsert(true)
		} else if ev.seq == a.pendSeq && len(a.pending) > 0 {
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
	}
}

// listen streams server updates into the event loop, reconnecting forever. A
// server that was stopped on purpose is not started again: `server stop` would
// mean nothing while a TUI is open.
func (a *App) listen(ctx context.Context) {
	stopped := false
	for ctx.Err() == nil {
		ch, err := a.c.Updates(ctx)
		if err != nil {
			_ = a.s.PostEvent(evDisconnect{stopped})
			if a.server.Start != nil && !stopped {
				_ = a.server.Start()
			}
			time.Sleep(time.Second)
			continue
		}
		stopped = false
		_ = a.s.PostEvent(evResync{})
		for u := range ch {
			if u.Kind == model.UpdateStopped {
				stopped = true
				continue
			}
			_ = a.s.PostEvent(evUpdate{u})
		}
		_ = a.s.PostEvent(evDisconnect{stopped})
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

// openProject opens the project of a.dir. A server of an older build does not
// know the call: the project opens when the server has restarted.
func (a *App) openProject() {
	v, err := a.c.OpenFolder(a.dir)
	if errors.Is(err, serverapi.ErrOldServer) {
		a.notify("the server is older than this neoharness; it restarts when its turns end, or now with :server restart", a.th.Wait)
		return
	}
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
	a.loadWorkspaces()
	a.loadWaits()
	if a.workspace == "" {
		return
	}
	vs, err := a.c.Sessions(a.workspace)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.sessions = map[string]model.SessionView{}
	a.order = nil
	for _, b := range a.bufs {
		if b.Kind == KindChat {
			b.history = chatHistory{}
			b.SetStream("")
		}
	}
	for _, v := range vs {
		a.sessions[v.Name] = v
		a.order = append(a.order, v.Name)
		a.setChatView(a.chat(v.Name), v)
		if a.plugins != nil {
			a.plugins.trackTurn(v)
		}
	}
	if a.plugins != nil {
		for name := range a.plugins.turns {
			if _, ok := a.sessions[name]; !ok {
				a.plugins.endTurn(name)
			}
		}
	}
	a.renderSessions()
	if a.artifacts, err = a.c.Artifacts(a.workspace); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
	for _, b := range a.bufs {
		if b.Kind == KindArtifact && b.Workspace == a.workspace {
			a.loadArtifact(b)
		}
	}
}

func (a *App) apply(u model.Update) {
	switch u.Kind {
	case model.UpdateWorkspace:
		if u.Summary == nil {
			return
		}
		i := slices.IndexFunc(a.workspaces, func(p model.WorkspaceView) bool { return p.Name == u.Workspace })
		if i < 0 {
			a.workspaces = append(a.workspaces, *u.Summary)
		} else {
			a.workspaces[i] = *u.Summary
		}
		a.restartWhenIdle()
	case model.UpdateWaits:
		a.setWaits(u.Waits)
	case model.UpdateDelta:
		// The text lands in the buffer now and shows on the next frame, so a
		// fast stream costs at most the frame budget.
		if u.Workspace == a.workspace && u.Session != "" {
			a.chat(u.Session).SetStream(u.Text)
		}
	case model.UpdateSession:
		if u.View != nil && u.Workspace == a.workspace {
			a.onView(*u.View)
		}
	case model.UpdatePluginEvent:
		if ev := u.PluginEvent; ev != nil && ev.Project == a.workspace {
			if a.plugins != nil && ev.Name == "turn.done" && a.plugins.turns[ev.Session].id == ev.Turn {
				a.plugins.endTurn(ev.Session)
			}
			v := a.sessions[ev.Session]
			v.Workspace, v.Name, v.Turn = ev.Project, ev.Session, ev.Turn
			a.pluginEvent(ev.Name, v, ev.Data)
		}
	case model.UpdateEvent:
		if u.Event == nil || u.Workspace != a.workspace {
			return
		}
		a.chat(u.Session).addLiveEvent(*u.Event)
		if a.rexOut != nil && !a.blurAt.IsZero() && u.Event.Kind == model.EventTurnEnd && u.Event.Parent == "" {
			a.rexDone++
			a.rexDoneSession = u.Session
		}
		switch {
		case u.Event.Parent != "":
			a.refreshSubagent(u.Session, u.Event.Parent)
		case u.Event.Kind == model.EventSubagent:
			a.refreshSubagent(u.Session, u.Event.ID)
		}
	case model.UpdateArtifact:
		if u.Workspace != a.workspace || u.Artifact == nil {
			return
		}
		v := a.sessions[u.Artifact.Session]
		v.Workspace, v.Name = u.Workspace, u.Artifact.Session
		a.pluginEvent("artifact.written", v, map[string]any{"artifact": u.Artifact.Name})
		a.artifacts = slices.DeleteFunc(a.artifacts, func(x model.Artifact) bool { return x.Name == u.Artifact.Name })
		a.artifacts = append([]model.Artifact{*u.Artifact}, a.artifacts...)
		if b, ok := a.bufs[artifactName(a.workspace, u.Artifact.Name)]; ok {
			a.loadArtifact(b)
			if e := b.Edit; e != nil && e.Dirty && u.Artifact.Version != e.Base {
				a.notify(fmt.Sprintf("%s wrote v%d while you edit · :w merges it, :e! takes it", u.Artifact.Session, u.Artifact.Version), a.th.Wait)
			}
		}
	case model.UpdateDeleted:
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
	if a.plugins != nil {
		a.plugins.endTurn(name)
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
	i := slices.IndexFunc(a.workspaces, func(p model.WorkspaceView) bool { return p.Name == a.workspace })
	if i < 0 {
		return
	}
	v := a.workspaces[i]
	if len(args) == 0 {
		for _, o := range model.LocalOptions {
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
			val, ok := v.Local(name)
			if !ok {
				_, err := model.LocalOptionNamed(name)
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
		a.notify(a.workspace+": "+strings.Join(set, " "), a.th.Done)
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

func (a *App) onView(v model.SessionView) {
	old, had := a.sessions[v.Name]
	a.sessions[v.Name] = v
	if a.plugins != nil {
		a.plugins.trackTurn(v)
	}
	if !had {
		a.order = append(a.order, v.Name)
	}
	a.setChatView(a.chat(v.Name), v)
	if had && old.State != v.State {
		a.pluginEvent("session.state", v, map[string]any{"old": old.State, "new": v.State})
	}
	if v.State == model.StateWaiting && (old.State != v.State ||
		v.Permission != nil && (old.Permission == nil || old.Permission.ID != v.Permission.ID)) {
		a.pluginEvent("session.waiting", v, map[string]any{"why": viewLabel(v)})
	}
	// A turn that ended may have reported the session's first command list.
	if had && old.State == model.StateRunning && v.State != model.StateRunning {
		if b := a.chat(v.Name); a.mode == modeInsert && a.cur.Buf == b {
			a.fetchCompletions(b, "")
		}
	}
	// A stopped turn sends no turn end, so its tool calls would spin forever.
	if v.State == model.StateIdle || v.State == model.StateBackground || v.State == model.StateResolved || v.State == model.StateFailed || v.Waiting == "paused" {
		a.chat(v.Name).settle(false)
	}
	a.renderSessions()
}

func (a *App) focusedOn(session string) bool {
	return a.cur != nil && a.cur.Buf.Kind == KindChat && a.cur.Buf.Session == session
}

func (a *App) setChatView(b *Buffer, v model.SessionView) {
	b.SetPending(v.Pending)
	b.SetWorking(v.State == model.StateRunning)
	b.SetSubagents(v.Subagents)
}

// chat returns the chat buffer of a session in the open workspace, creating it.
func (a *App) chat(session string) *Buffer {
	name := chatName(a.workspace, session)
	if b, ok := a.bufs[name]; ok {
		return b
	}
	b := newChat(a.workspace, session)
	b.turns = a.useTurnLayout()
	a.bufs[name] = b
	return b
}

// --- screens ---

// enterWorkspace opens a project: one window, on the session that moved last.
func (a *App) enterWorkspace(name string) {
	if a.workspace != name {
		a.rexDone, a.rexDoneSession = 0, ""
		if a.plugins != nil {
			for session := range a.plugins.turns {
				a.plugins.endTurn(session)
			}
		}
		if a.picker != nil && a.picker.plugin != nil {
			a.closePicker()
		}
	}
	a.workspace = name
	a.sessionsBuf = newBuffer("neoharness://"+name+"/sessions", KindSessions)
	a.bufs[a.sessionsBuf.Name] = a.sessionsBuf
	a.resync()

	a.pane = nil
	a.cur = newWindow(a.lastBuf())
	a.root = leaf(a.cur, 1)
	a.mode = modeNormal
}

// lastSession is the open session that moved last, or else the last resolved
// one; empty when the project has none. A coordinator nobody wrote to is
// not what the person worked in.
func (a *App) lastSession() string {
	better := func(v, than model.SessionView) bool {
		if r, s := v.State == model.StateResolved, than.State == model.StateResolved; r != s {
			return s
		}
		if v, s := a.unused(v), a.unused(than); v != s {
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

// unused says a session is a coordinator with an empty chat.
func (a *App) unused(v model.SessionView) bool {
	return v.Role == model.RoleCoordinator && v.Empty
}

// lastBuf is the chat of lastSession, or the list when there is no session.
func (a *App) lastBuf() *Buffer {
	if n := a.lastSession(); n != "" {
		return a.chat(n)
	}
	return a.sessionsBuf
}

func (a *App) windowOf(session string) *Window {
	for _, w := range a.root.windows() {
		if w.Buf.Kind == KindChat && w.Buf.Session == session {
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
func (a *App) toPane(b *Buffer) {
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
// session takes the list's place, beside the coordinator, and <C-o> brings
// the list back.
func (a *App) leaveList() bool {
	return a.cur.Buf.Kind == KindSessions
}

// openArtifact shows an artifact in the current window, as gf opens a file;
// <C-o> goes back.
func (a *App) openArtifact(name string) { a.openDoc(a.workspace, name) }

// openDoc shows a document of a workspace, or of the server's scope, in the
// current window.
func (a *App) openDoc(scope, name string) {
	b, ok := a.bufs[artifactName(scope, name)]
	if !ok {
		b = newArtifact(scope, name)
	}
	if _, ok := a.loadArtifact(b); !ok {
		return
	}
	a.bufs[b.Name] = b
	a.showBuf(a.cur, b)
	a.mode = modeNormal
}

// showBuf shows a buffer in a window. An artifact's cursor is its place in
// the source, so the window takes it from there.
func (a *App) showBuf(w *Window, b *Buffer) {
	w.show(b)
	if b.Edit != nil {
		a.toWindow(w)
	}
}

// mention is an artifact name in a text, from byte start to end.
type mention struct {
	name       string
	start, end int
}

// mentions finds the artifact names in s, as whole words. A name that is
// one plain word (plan, notes) is a link only in code, where an agent quotes
// it; in prose it is too often just the word.
func (a *App) mentions(s string, code bool) []mention {
	var out []mention
	for _, art := range a.artifacts {
		if !code && !strings.ContainsAny(art.Name, "-_0123456789") {
			continue
		}
		for i := 0; ; {
			j := strings.Index(s[i:], art.Name)
			if j < 0 {
				break
			}
			start, end := i+j, i+j+len(art.Name)
			if (start == 0 || !nameByte(s[start-1])) && (end == len(s) || !nameByte(s[end])) {
				out = append(out, mention{art.Name, start, end})
			}
			i = end
		}
	}
	slices.SortFunc(out, func(x, y mention) int { return x.start - y.start })
	return out
}

func nameByte(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' }

// linkify marks the artifact names in a chat line as links.
func (a *App) linkify(spans []Span) []Span {
	if len(a.artifacts) == 0 {
		return spans
	}
	var out []Span
	for _, sp := range spans {
		at := 0
		for _, m := range a.mentions(sp.Text, sp.Style == a.th.Code) {
			if m.start < at {
				continue
			}
			out = append(out, Span{sp.Text[at:m.start], sp.Style}, Span{sp.Text[m.start:m.end], a.th.Link()})
			at = m.end
		}
		out = append(out, Span{sp.Text[at:], sp.Style})
	}
	return out
}

// artifactAt is the artifact named in a line under column col, else the
// first one named in it.
func (a *App) artifactAt(l Line, col int) string {
	text := l.Text()
	var ms []mention
	at := 0
	for _, sp := range l.Spans {
		for _, m := range a.mentions(sp.Text, sp.Style == a.th.Code) {
			m.start, m.end = m.start+at, m.end+at
			ms = append(ms, m)
		}
		at += len(sp.Text)
	}
	if len(ms) == 0 {
		return ""
	}
	col -= l.prefixWidth()
	for _, m := range ms {
		if c := width(text[:m.start]); col >= c && col < c+width(m.name) {
			return m.name
		}
	}
	return ms[0].name
}

// mdLink finds markdown links and bare URLs: [label](url), <url>, url.
var mdLink = regexp.MustCompile(`\[([^\]]*)\]\(<?([^)\s>]+)>?[^)]*\)|<?(https?://[^\s>)\]]+)`)

// mdRefLink finds reference links, [label][id] and [label][], and refURL
// the definitions they point to, [id]: url.
var (
	mdRefLink = regexp.MustCompile(`\[([^\]]+)\]\[([^\]]*)\]`)
	refURL    = regexp.MustCompile(`^ {0,3}\[([^\]]+)\]:\s*<?([^\s>]+)`)
)

// refURLs are an artifact's reference definitions by their lower-case id.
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
	col := w.Col - l.prefixWidth()
	var under Span
	for _, sp := range l.Spans {
		if col < width(sp.Text) {
			under = sp
			break
		}
		col -= width(sp.Text)
	}
	src := l.Text()
	b := w.Buf
	switch {
	case b.Edit != nil && l.Src > 0:
		src = string(b.Edit.Src[l.Src-1])
		// A raw line shows the link itself: the one around the cursor.
		if b.Edit.isRaw(l.Src - 1) {
			off := len(string([]rune(src)[:a.posAt(w, w.Cur, w.Col).off]))
			for _, m := range mdLink.FindAllStringSubmatchIndex(src, -1) {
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
					return refTarget(src, m, refURLs(b.Edit.Src))
				}
			}
			return ""
		}
	case l.Block < len(b.blocks) && b.blocks[l.Block].text != "":
		src = b.blocks[l.Block].text
	}
	var urls, labels []string
	for _, m := range mdLink.FindAllStringSubmatch(src, -1) {
		if m[3] != "" {
			m[1], m[2] = m[3], m[3]
		}
		if linkStyle(a.th, m[2]) == under.Style {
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
		url = a.prURL()
	}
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

// loadArtifact reads an artifact's text into its buffer.
func (a *App) loadArtifact(b *Buffer) (model.Artifact, bool) {
	art, text, err := a.c.Artifact(b.Workspace, b.Artifact)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return art, false
	}
	b.SetDoc(art, text)
	return art, true
}

// --- rendering lists ---

// wakeLabel says when an idle session wakes, if it asked to be woken. A
// passed time says nothing: the server clears it when the wake-up comes.
func wakeLabel(v model.SessionView) string {
	if v.State != model.StateIdle || !v.WakeAt.After(time.Now()) {
		return ""
	}
	return "wakes at " + v.WakeAt.Local().Format("15:04")
}

// resolvedRow is the Item of the row that folds the resolved sessions. A
// session name cannot hold a NUL.
const resolvedRow = "\x00resolved"

// queuedRow starts the Item of a queued message's rows, then when it was
// queued: <CR> on one sends the queue now, x or dd takes it back.
const queuedRow = "\x00queued"

// toolRow starts the Item of a tool call's row, then the call's ID: <CR> on
// one opens its diff or output.
const toolRow = "\x00tool"

func (a *App) renderSessions() {
	if a.sessionsBuf == nil {
		return
	}
	th := a.th
	// The coordinator is not a session; <leader>c goes to it.
	names := a.listOrder()
	nameW := 0
	for _, n := range names {
		nameW = max(nameW, width(n))
	}
	shown := map[string]bool{}
	if a.root != nil {
		for _, w := range a.root.windows() {
			if w.Buf.Kind == KindChat {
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
	rows := func(n string) []Line {
		v := a.sessions[n]
		nameSt, info := th.Fg2, ""
		if shown[n] {
			nameSt = th.Fg.Bold(true)
		}
		if v.State == model.StateResolved {
			nameSt = th.Fg3
		}
		info = wakeLabel(v)
		if v.State == model.StateBackground {
			info = viewLabel(v)
		}
		if v.Queued > 0 {
			info = strings.TrimSpace(fmt.Sprintf("+%d queued  %s", v.Queued, info))
		}
		spans := []Span{
			{a.glyph(v.State) + " ", th.state(v.State)},
			{pad(n, nameW+2), nameSt},
			{info, th.Fg3},
		}
		if !v.Since.IsZero() {
			// One column of the row's width is its prefix, one stays blank
			// at the edge.
			t := ago(now.Sub(v.Since))
			used := 0
			for _, s := range spans {
				used += width(s.Text)
			}
			spans = append(spans, Span{strings.Repeat(" ", max(boardW-1-used-width(t), 1)) + t, th.Fg3})
		}
		out := []Line{{
			Prefix: []Span{{" ", th.Fg}},
			Spans:  spans,
			Item:   n,
			Tint:   tint(n),
		}}
		// What a waiting session needs, to read without opening it.
		var need []Span
		if v.State == model.StateWaiting {
			switch {
			case v.Permission != nil:
				need = []Span{{"permission · " + v.Permission.Tool, th.Wait}, {"  " + flatten(v.Permission.Detail), th.Fg}}
			case v.Waiting == "paused":
				need = []Span{{"paused", th.Wait}, {"  write to continue", th.Fg3}}
			}
		}
		if need != nil {
			out = append(out, Line{Prefix: []Span{{"   ", th.Fg}}, Spans: need, Item: n, Tint: tint(n)})
		}
		for _, row := range a.pluginWidgets("session_row", v, boardW-3, false).lines(boardW - 3) {
			if len(row.Spans) != 0 {
				out = append(out, Line{Prefix: []Span{{"   ", th.Fg}}, Spans: row.Spans, Item: n, Tint: tint(n)})
			}
		}
		return out
	}
	row := func(n string) Line { return rows(n)[0] }
	// A row changes group only when the person is not on the board or the
	// command line; then it settles with a tint.
	hold := a.mode == modeCommand || a.cur != nil && a.cur.Buf.Kind == KindSessions
	group := func(s model.State) model.State {
		if s == "" {
			return model.StateIdle
		}
		return s
	}
	groups := map[model.State][]string{}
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
	var lines []Line
	for _, s := range []model.State{model.StateWaiting, model.StateFailed, model.StateRunning, model.StateBackground, model.StateIdle} {
		if len(groups[s]) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, Line{})
		}
		lines = append(lines, Line{Prefix: []Span{{" ", th.Fg}}, Spans: []Span{{fmt.Sprintf("%s · %d", stateLabel(s), len(groups[s])), th.Fg3}}})
		for _, n := range groups[s] {
			lines = append(lines, rows(n)...)
		}
	}
	if done := groups[model.StateResolved]; len(done) > 0 {
		fold := "▸"
		if a.showResolved {
			fold = "▾"
		}
		if len(lines) > 0 {
			lines = append(lines, Line{})
		}
		lines = append(lines, Line{
			Prefix: []Span{{" ", th.Fg}},
			Spans:  []Span{{fmt.Sprintf("%s %d resolved", fold, len(done)), th.Fg3}},
			Item:   resolvedRow,
		})
		if a.showResolved {
			for _, n := range done {
				lines = append(lines, row(n))
			}
		}
	}
	if len(lines) == 0 {
		lines = []Line{{Prefix: []Span{{" ", th.Fg}}, Spans: []Span{{"no sessions yet", th.Fg3}}}}
	}
	a.sessionsBuf.SetLines(lines)
}

// boardWin is the window that shows the board, nil when it is closed.
func (a *App) boardWin() *Window {
	if a.root == nil {
		return nil
	}
	for _, w := range a.root.windows() {
		if w.Buf.Kind == KindSessions {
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
	if a.cur.Buf.Kind != KindSessions || !ok {
		return
	}
	if v.Reply == "" {
		a.notify(n+": no reply yet", a.th.Fg3)
		return
	}
	a.notify(n+": "+flatten(v.Reply), a.th.Fg2)
}

// listOrder is the sessions in display order: open ones by age, resolved last.
// The coordinator is left out; callers that want it put it first.
func (a *App) listOrder() []string {
	var open, done []string
	for _, n := range a.order {
		if n == model.Coordinator {
			continue
		}
		if a.sessions[n].State == model.StateResolved {
			done = append(done, n)
		} else {
			open = append(open, n)
		}
	}
	return append(open, done...)
}

// allSessions is listOrder with the coordinator first, when there is one.
func (a *App) allSessions() []string {
	if _, ok := a.sessions[model.Coordinator]; ok {
		return append([]string{model.Coordinator}, a.listOrder()...)
	}
	return a.listOrder()
}

// --- notices ---

func (a *App) notify(text string, st tcell.Style) {
	a.notice, a.noticeSt = text, st
	a.logMessage(text, st)
}

// logMessage adds a line to :messages without showing it on the bottom line.
func (a *App) logMessage(text string, st tcell.Style) {
	a.messages = append(a.messages, Line{
		Prefix: []Span{{" " + time.Now().Format("15:04:05") + "  ", a.th.Fg3}},
		Spans:  []Span{{text, st}},
	})
	a.messagesBuf.SetLines(a.messages)
}

func pad(s string, n int) string {
	if w := width(s); w < n {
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
	for _, v := range a.sessions {
		a.pluginEvent("ui.back", v, map[string]any{"away": away.Seconds()})
	}
}
