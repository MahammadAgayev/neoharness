// Package tui is the neoharness workspace: a terminal UI with Neovim's
// fundamentals. Every view is a buffer, buffers are shown in windows, windows
// split, and keys are modal: Normal to move and act, Insert to write to an
// agent, Command-line for `:` commands, and <Space> as the leader for
// pickers.
//
// The TUI holds no state the hub does not also hold. It talks to the hub
// only through hubapi, so it can be closed and reopened at any time.
package tui

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	lua "github.com/yuin/gopher-lua"

	"github.com/MahammadAgayev/neoharness/api/hubapi"
	"github.com/MahammadAgayev/neoharness/api/model"
)

// Client is the part of hubapi the TUI uses. An interface so tests can drive
// the UI without a hub.
type Client interface {
	Workspaces() ([]model.WorkspaceView, error)
	OpenFolder(dir string) (model.WorkspaceView, error)
	CreateWorkspace(name, pin string) error
	SetFolder(name, pin string) error
	SetLocal(name, option, agent string) error
	DeleteWorkspace(name string) error
	DeletedWorkspaces() ([]string, error)
	RestoreWorkspace(name string) error
	Threads(workspace string) ([]model.ThreadView, error)
	Artifacts(workspace string) ([]model.Artifact, error)
	Artifact(workspace, name string) (model.Artifact, string, error)
	EditArtifact(workspace, name, text, baseText string, base int, force bool) (model.Artifact, string, error)
	OpenThread(workspace, name, brief, location string) error
	Events(workspace, thread string, tail int) ([]model.Event, error)
	Completions(workspace, thread, query string) (model.Completions, error)
	Info() (hubapi.Info, error)
	Send(workspace, thread, text string, images ...[]byte) error
	SendNow(workspace, thread, text string, images ...[]byte) error
	Stop(workspace, thread string) error
	TakeBack(workspace, thread string) error
	Unqueue(workspace, thread string, at time.Time) error
	Resolve(workspace, thread string) error
	Delete(workspace, thread string) error
	Reopen(workspace, thread string) error
	Answer(workspace, thread, id string, d model.Decision, msg string) error
	Waits() ([]model.Wait, error)
	Status() (model.Status, error)
	Journal(limit int) ([]model.JournalEntry, error)
	Seen(workspace, thread string, at time.Time) error
	Dismiss(workspace, thread, id string) error
	SetFocusOff(off bool) error
	Updates(ctx context.Context) (<-chan model.Update, error)
}

var _ Client = (*hubapi.Client)(nil)

// historyTail is how much of each transcript is loaded on open.
const historyTail = 2000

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
	evError struct{ text string }
)

func (evUpdate) When() time.Time     { return time.Now() }
func (evResync) When() time.Time     { return time.Now() }
func (evDisconnect) When() time.Time { return time.Now() }
func (evTick) When() time.Time       { return time.Now() }
func (evKeyTimeout) When() time.Time { return time.Now() }
func (evComplete) When() time.Time   { return time.Now() }
func (evError) When() time.Time      { return time.Now() }

// App is the whole UI.
type App struct {
	s  *canvas
	c  Client
	th *Theme
	// openURL runs the system opener on a URL; tests replace it.
	openURL func(open, url string) error

	root *node
	cur  *Window
	bufs map[string]*Buffer

	// dir is the project's folder, which Run opens.
	dir        string
	workspaces []model.WorkspaceView
	workspace  string
	threads    map[string]model.ThreadView
	order      []string
	artifacts  []model.Artifact
	// stopping are the threads the person stopped here, until their turn ends.
	stopping map[string]bool

	workspacesBuf *Buffer
	threadsBuf    *Buffer
	// pane is the window on the right that <leader>t opens. It shows the
	// threads list, and the threads opened from it.
	pane         *Window
	showResolved bool
	// lastChat is the chat window that had focus last: what the waits list
	// opens a thread in, as Vim's quickfix opens in the previous window.
	lastChat *Window
	// layouts are the windows of the workspaces left this session, so
	// opening one again shows its splits as they were.
	layouts     map[string]layout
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
	cfgName     string
	cfgDefaults bool
	cfgLoading  bool
	cfgCmds     []string
	// imaps are the Insert maps; iheld and ikeys are the keys that wait for
	// one, iflush is set while they go in as typed.
	imaps   map[string]func(int)
	iheld   []*tcell.EventKey
	ikeys   []string
	iflush  bool
	pending []string
	pendSeq int
	count   int
	cmd     *cmdline
	picker  *picker
	menu    *menu
	toasts  []*toast
	// away is the last view of each thread in the workspaces that are not
	// open, by workspace and name, so their changes toast too.
	away     map[string]model.ThreadView
	awayText map[string]string // their reply in the running turn, first line
	menuShut int               // the word whose menu <Esc> closed, or -1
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
	// recapOpen holds the chats, by recapKey, that show their recap card:
	// the person came back to a recap they had not closed. recapSeen is
	// the time of the recap they closed last in each.
	recapOpen map[string]bool
	recapSeen map[string]time.Time
	// boardAt is the state each board row is grouped by: it lags the
	// thread's while the person is on the board or the command line, so no
	// row moves under them. settleUntil is when a moved row's tint goes.
	boardAt     map[string]model.State
	settleUntil map[string]time.Time
	// waits is the hub's waits list, every workspace, in the order ]q walks
	// it (waits.go). waitAt is the key of the wait ]q went to last. seenFrom is when each chat on
	// screen began to show, for the seen dwell; seenSent the chats said seen
	// since.
	waits  []model.Wait
	waitAt string
	// landed is the thread ]q went to and the brief of its wait when that
	// wait has no card, as a review: it shows until the thread runs again,
	// though the hub drops the review once the person sees the thread.
	landed struct{ workspace, thread, brief string }
	// status is how all the work stands, from the attention agent, and
	// backShown keeps the card that says it and what is next, from when the
	// person comes back to their next key.
	status    model.Status
	backShown bool
	// wsJumps are the jumps into another workspace, the newest last, for
	// <C-o>: each window keeps its own jumps, and a workspace its windows.
	wsJumps  []wsJump
	seenFrom map[string]time.Time
	seenSent map[string]bool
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
	// event; wakeAt is when the next timer is due; dirty says a hub event
	// changed what shows since the last frame, at lastFrame; frames counts
	// them.
	after     func(time.Duration, tcell.Event)
	wakeAt    time.Time
	dirty     bool
	lastFrame time.Time
	frames    int
	pasting   bool
	hub       Hub
	// newer is this binary's version while the hub runs another: the hub
	// restarts on it once no turn runs.
	newer string
	// reg is the unnamed register: every yank and delete, in any window.
	// ctrlR is <C-r> in Insert waiting for the register it names.
	reg   register
	ctrlR bool
}

// Hub is what the TUI does to the hub process beyond its API.
type Hub struct {
	// Start starts the hub again when it stops answering.
	Start func() error
	// Restart stops the hub and starts the one of this binary.
	Restart func() error
	// Version is the commit of the binary Restart starts; a hub of another one
	// restarts on it. Not this process's own commit: after an update a TUI
	// still runs the old binary, and would restart the new hub without end.
	Version func() string
}

// Run opens the project of a folder on a terminal and blocks until the user
// quits.
func Run(c Client, hub Hub, dir string) error {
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
	// Focus tells when the person comes back, for the recap.
	s.EnableFocus()
	a := newApp(s, c)
	a.hub = hub
	a.dir = dir
	a.openProject()
	a.loadConfig(filepath.Join(filepath.Dir(hubapi.SocketPath()), "init.lua"))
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
		openURL:     func(open, url string) error { return exec.Command(open, url).Start() },
		bufs:        map[string]*Buffer{},
		threads:     map[string]model.ThreadView{},
		comps:       map[string]model.Completions{},
		compBusy:    map[string]bool{},
		menuShut:    -1,
		now:         time.Now,
		recapOpen:   map[string]bool{},
		recapSeen:   map[string]time.Time{},
		boardAt:     map[string]model.State{},
		seenFrom:    map[string]time.Time{},
		seenSent:    map[string]bool{},
		settleUntil: map[string]time.Time{},
	}
	a.after = func(d time.Duration, ev tcell.Event) {
		time.AfterFunc(d, func() { _ = a.s.PostEvent(ev) })
	}
	a.workspacesBuf = newBuffer("neoharness://workspaces", KindWorkspaces)
	a.messagesBuf = newBuffer("neoharness://messages", KindMessages)
	a.messagesBuf.SetLines([]Line{{Prefix: []Span{{" ", a.th.Fg}}, Spans: []Span{{"no messages yet", a.th.Fg3}}}})
	a.bufs[a.workspacesBuf.Name] = a.workspacesBuf
	a.bufs[a.messagesBuf.Name] = a.messagesBuf
	a.cmd = &cmdline{}
	a.builtin = a.normalBindings()
	a.runConfig(defaultsLua, "defaults.lua", true)
	a.loadWorkspaces()
	a.loadWaits()
	a.showWorkspaces()
	return a
}

func (a *App) loop() {
	a.draw()
	for !a.quit {
		urgent := a.take(a.s.PollEvent())
		// Drain whatever else is queued before drawing again, so a burst of
		// hub events costs one frame, not one each.
		for !a.quit && a.s.HasPendingEvent() {
			urgent = a.take(a.s.PollEvent()) || urgent
		}
		a.frame(urgent)
	}
}

func (a *App) handle(ev tcell.Event) {
	switch ev := ev.(type) {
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
			a.notify("reconnected to the hub", a.th.Run)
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
				a.notify("the hub stopped; neoharness hub start brings it back", a.th.Alert)
			} else {
				a.notify("lost the hub; reconnecting…", a.th.Alert)
			}
		}
	case evRedraw:
		a.dirty = true
	case evError:
		a.notify(ev.text, a.th.Alert)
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

// listen streams hub updates into the event loop, reconnecting forever. A
// hub that was stopped on purpose is not started again: `hub stop` would
// mean nothing while a TUI is open.
func (a *App) listen(ctx context.Context) {
	stopped := false
	for ctx.Err() == nil {
		ch, err := a.c.Updates(ctx)
		if err != nil {
			_ = a.s.PostEvent(evDisconnect{stopped})
			if a.hub.Start != nil && !stopped {
				_ = a.hub.Start()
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

// --- state from the hub ---

func (a *App) loadWorkspaces() {
	ps, err := a.c.Workspaces()
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.workspaces = ps
	a.renderWorkspaces()
}

// openProject opens the project of a.dir. A hub of an older build does not
// know the call: the project opens when the hub has restarted.
func (a *App) openProject() {
	if a.dir == "" {
		a.resync()
		return
	}
	v, err := a.c.OpenFolder(a.dir)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.loadWorkspaces()
	a.enterWorkspace(v.Name)
}

func (a *App) createWorkspace(name, pin string) {
	// The hub runs in another folder, so a relative path must become absolute
	// here, where the user typed it.
	if pin != "" && !strings.HasPrefix(pin, "~") {
		if abs, err := filepath.Abs(pin); err == nil {
			pin = abs
		}
	}
	if err := a.c.CreateWorkspace(name, pin); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.loadWorkspaces()
	a.openWorkspace(name)
	a.insert('i')
}

// resync reloads everything after a (re)connect, keeping windows on the
// buffers they showed.
func (a *App) resync() {
	a.loadWorkspaces()
	a.loadWaits()
	if a.workspace == "" {
		return
	}
	vs, err := a.c.Threads(a.workspace)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.threads = map[string]model.ThreadView{}
	a.order = nil
	for _, v := range vs {
		a.threads[v.Name] = v
		a.order = append(a.order, v.Name)
		a.loadHistory(v)
	}
	a.renderThreads()
	if a.artifacts, err = a.c.Artifacts(a.workspace); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
	for _, b := range a.bufs {
		if b.Kind == KindArtifact && b.Workspace == a.workspace {
			a.loadArtifact(b)
		}
	}
}

func (a *App) loadHistory(v model.ThreadView) {
	b := a.chat(v.Name)
	evs, err := a.c.Events(a.workspace, v.Name, historyTail)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b.blocks = nil
	for _, e := range evs {
		b.AddEvent(e)
	}
	b.settle(v.State == model.StateRunning)
	b.SetWorking(v.State == model.StateRunning)
	b.SetAsking(v.QuestionID != "")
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
		a.renderWorkspaces()
		a.restartWhenIdle()
	case model.UpdateWaits:
		a.setWaits(u.Waits)
	case model.UpdateStatus:
		if u.Status != nil {
			a.status = *u.Status
			a.followWaits()
		}
	case model.UpdateDelta:
		// The text lands in the buffer now and shows on the next frame, so a
		// fast stream costs at most the frame budget.
		if u.Workspace == a.workspace && u.Thread != "" {
			a.chat(u.Thread).SetStream(u.Text)
		}
	case model.UpdateThread:
		switch {
		case u.View == nil:
		case u.Workspace == a.workspace:
			a.onView(*u.View)
		default:
			a.awayView(u.Workspace, *u.View)
		}
	case model.UpdateEvent:
		if u.Event != nil && u.Event.Kind == model.EventNotice {
			a.showNotice(u.Workspace, *u.Event)
		}
		if u.Event != nil && u.Event.Kind == model.EventError {
			a.toastIn(u.Workspace, u.Thread, Span{"✗", a.th.Alert}, u.Event.Text, a.th.Alert, 8*time.Second)
		}
		if u.Workspace == a.workspace && u.Event != nil {
			a.chat(u.Thread).AddEvent(*u.Event)
		} else if u.Event != nil && u.Event.Kind == model.EventText {
			a.awayReply(u.Workspace, u.Thread, u.Event.Text)
		}
		if u.Event != nil && u.Event.Kind == model.EventTurnEnd && u.Event.Level == model.LevelNotice {
			a.turnEnded(u.Workspace, u.Thread)
		}
	case model.UpdateArtifact:
		if u.Workspace == model.HubScope && u.Artifact != nil {
			if b, ok := a.bufs[artifactName(model.HubScope, u.Artifact.Name)]; ok {
				a.loadArtifact(b)
			}
			return
		}
		if u.Workspace != a.workspace || u.Artifact == nil {
			return
		}
		a.artifacts = slices.DeleteFunc(a.artifacts, func(x model.Artifact) bool { return x.Name == u.Artifact.Name })
		a.artifacts = append([]model.Artifact{*u.Artifact}, a.artifacts...)
		if b, ok := a.bufs[artifactName(a.workspace, u.Artifact.Name)]; ok {
			a.loadArtifact(b)
			if e := b.Edit; e != nil && e.Dirty && u.Artifact.Version != e.Base {
				a.notify(fmt.Sprintf("%s wrote v%d while you edit · :w merges it, :e! takes it", u.Artifact.Thread, u.Artifact.Version), a.th.Wait)
			}
		}
	case model.UpdateDeleted:
		switch {
		case u.Thread == "":
			a.dropWorkspace(u.Workspace)
		case u.Workspace == a.workspace:
			a.dropThread(u.Thread)
		}
	}
}

// dropThread forgets a deleted thread. Windows that showed it show the
// session that moved last instead.
func (a *App) dropThread(name string) {
	if _, ok := a.threads[name]; !ok {
		return
	}
	delete(a.threads, name)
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
	a.renderThreads()
	a.notify(name+" deleted", a.th.Fg3)
}

// setFolder changes the open workspace's folder. A relative path is made
// absolute here, where the user typed it, as createWorkspace does.
func (a *App) setFolder(dir string) {
	if !strings.HasPrefix(dir, "~") {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}
	if err := a.c.SetFolder(a.workspace, dir); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.notify(a.workspace+" now works in "+shortHome(dir), a.th.Done)
}

// localOptions are the options :setlocal sets in a workspace: the agents its
// roles run, what a reopened thread with a full context does, the context
// percent at which a session compacts by itself, and the widest column of
// reading text.
var localOptions = []string{"coordinator", "threads", "reopen_compact", "auto_compact", "textwidth"}

// setLocal runs :setlocal in the open workspace, as Vim does: name=agent
// sets an option, name& goes back to the config, and name or name? shows
// it. No argument shows them all.
func (a *App) setLocal(args []string) {
	i := slices.IndexFunc(a.workspaces, func(p model.WorkspaceView) bool { return p.Name == a.workspace })
	if i < 0 {
		return
	}
	v := a.workspaces[i]
	values := map[string]string{"coordinator": v.CoordinatorAgent, "threads": v.ThreadsAgent, "reopen_compact": v.ReopenCompact,
		"auto_compact": strconv.Itoa(v.AutoCompact), "textwidth": strconv.Itoa(v.TextWidth)}
	if len(args) == 0 {
		args = localOptions
	}
	var shown, set []string
	for _, w := range args {
		name, agentName, assign := strings.Cut(w, "=")
		if reset := strings.HasSuffix(w, "&"); reset {
			name, agentName, assign = strings.TrimSuffix(w, "&"), "", true
		}
		if !assign {
			name = strings.TrimSuffix(name, "?")
			val, ok := values[name]
			if !ok {
				a.notify("no option "+name+"; the options are "+strings.Join(localOptions, ", "), a.th.Alert)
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

// dropWorkspace forgets a deleted workspace, and leaves it for the
// workspaces screen if it was open.
func (a *App) dropWorkspace(name string) {
	a.workspaces = slices.DeleteFunc(a.workspaces, func(p model.WorkspaceView) bool { return p.Name == name })
	delete(a.layouts, name)
	a.renderWorkspaces()
	if a.workspace == name {
		a.workspace = ""
		a.threads = map[string]model.ThreadView{}
		a.order = nil
		a.threadsBuf = nil
		a.showWorkspaces()
	}
	a.notify(name+" deleted · :restore "+name+" brings it back", a.th.Fg3)
}

// restoreWorkspace is :restore. Without a name it lists what can come back.
func (a *App) restoreWorkspace(name string) {
	if name == "" {
		names, err := a.c.DeletedWorkspaces()
		switch {
		case err != nil:
			a.notify(err.Error(), a.th.Alert)
		case len(names) == 0:
			a.notify("no deleted workspaces", a.th.Fg3)
		default:
			a.notify("deleted: "+strings.Join(names, ", ")+" · :restore <name>", a.th.Fg3)
		}
		return
	}
	if err := a.c.RestoreWorkspace(name); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.loadWorkspaces()
	a.notify(name+" restored", a.th.Fg2)
}

// askDeleteWorkspace asks before hiding a workspace and stopping its turns.
func (a *App) askDeleteWorkspace(name string) {
	a.notice, a.noticeSt = "delete the workspace "+name+" and stop its threads? y/n", a.th.Wait
	a.confirm = func() {
		if err := a.c.DeleteWorkspace(name); err != nil {
			a.notify(err.Error(), a.th.Alert)
		}
	}
}

// askDelete asks before deleting a thread: it cannot be undone.
func (a *App) askDelete(name string) {
	if name == model.Coordinator {
		a.notify("the coordinator cannot be deleted", a.th.Fg3)
		return
	}
	a.notice, a.noticeSt = "delete "+name+" and its transcript? y/n", a.th.Wait
	a.confirm = func() {
		if err := a.c.Delete(a.workspace, name); err != nil {
			a.notify(err.Error(), a.th.Alert)
		}
	}
}

func (a *App) onView(v model.ThreadView) {
	old, had := a.threads[v.Name]
	a.threads[v.Name] = v
	if !had {
		a.order = append(a.order, v.Name)
	}
	a.chat(v.Name).SetPending(v.Pending)
	a.chat(v.Name).SetTodos(v.Todos)
	a.chat(v.Name).SetWorking(v.State == model.StateRunning)
	a.chat(v.Name).SetAsking(v.QuestionID != "")
	// A turn makes the recap old news; its next one waits for the next return.
	if v.State == model.StateRunning {
		delete(a.recapOpen, a.recapKey(v.Name))
		if a.landed.workspace == a.workspace && a.landed.thread == v.Name {
			a.landed = struct{ workspace, thread, brief string }{}
		}
	}
	// A turn that ended may have reported the thread's first command list.
	if had && old.State == model.StateRunning && v.State != model.StateRunning {
		if b := a.chat(v.Name); a.mode == modeInsert && a.cur.Buf == b {
			a.fetchCompletions(b, "")
		}
	}
	// A stopped turn sends no turn end, so its tool calls would spin forever.
	if v.State == model.StateIdle || v.State == model.StateBackground || v.State == model.StateResolved || v.State == model.StateFailed || v.Waiting == "paused" {
		a.chat(v.Name).settle(false)
	}
	a.refreshTodo(v)
	// The person stopped it: the chat says so, and a toast would repeat it.
	if had && old.State != v.State && a.stopping[v.Name] {
		delete(a.stopping, v.Name)
	} else {
		a.toastView(a.workspace, old, v, had)
	}
	a.renderThreads()
}

func (a *App) focusedOn(thread string) bool {
	return a.cur != nil && a.cur.Buf.Kind == KindChat && a.cur.Buf.Thread == thread
}

// chat returns the chat buffer of a thread in the open workspace, creating it.
func (a *App) chat(thread string) *Buffer {
	name := chatName(a.workspace, thread)
	if b, ok := a.bufs[name]; ok {
		return b
	}
	b := newChat(a.workspace, thread)
	a.bufs[name] = b
	return b
}

// --- screens ---

// layout is a workspace's windows: the tree, the focus, the pane, and the
// threads list the pane shows.
type layout struct {
	root      *node
	cur, pane *Window
	threads   *Buffer
}

// saveLayout keeps the open workspace's windows before another screen takes
// their place.
func (a *App) saveLayout() {
	if a.workspace == "" || a.threadsBuf == nil {
		return
	}
	root, cur := a.root, a.cur
	if root == nil || cur == nil || cur.Buf == a.workspacesBuf {
		return
	}
	if a.layouts == nil {
		a.layouts = map[string]layout{}
	}
	a.layouts[a.workspace] = layout{root, cur, a.pane, a.threadsBuf}
}

func (a *App) showWorkspaces() {
	a.saveLayout()
	w := newWindow(a.workspacesBuf)
	w.Follow = false
	w.Cur = 4
	// The cursor starts on the workspace you came from.
	for i, l := range a.workspacesBuf.Lines(80, a.th, a.spin) {
		if a.workspace != "" && l.Item == a.workspace {
			w.Cur = i
		}
	}
	a.root = leaf(w, 1)
	a.cur = w
	a.mode = modeNormal
}

// wsJump is where a jump into another workspace came from, and the window
// it landed in with that window's jumps then: <C-o> goes back to from while
// that window has not moved since.
type wsJump struct {
	from string
	win  *Window
	buf  *Buffer
	n    int
}

func (a *App) openWorkspace(name string) {
	from := a.workspace
	a.enterWorkspace(name)
	if from == "" || from == name || a.workspace != name {
		return
	}
	a.wsJumps = append(a.wsJumps, wsJump{from: from})
	if len(a.wsJumps) > maxJumps {
		a.wsJumps = a.wsJumps[1:]
	}
	a.markLanding()
}

// markLanding makes the window in focus now the landing of the last jump
// into a workspace.
func (a *App) markLanding() {
	if len(a.wsJumps) == 0 {
		return
	}
	j := &a.wsJumps[len(a.wsJumps)-1]
	j.win, j.buf, j.n = a.cur, a.cur.Buf, len(a.cur.jumps)
}

func (a *App) enterWorkspace(name string) {
	if !slices.ContainsFunc(a.workspaces, func(p model.WorkspaceView) bool { return p.Name == name }) {
		a.notify("no workspace "+name, a.th.Alert)
		return
	}
	a.saveLayout()
	// The threads of the workspace left behind keep toasting from where
	// they are now.
	if a.away == nil {
		a.away = map[string]model.ThreadView{}
	}
	for n, v := range a.threads {
		a.away[a.workspace+"\x00"+n] = v
	}
	a.workspace = name
	if l, ok := a.layouts[name]; ok {
		a.threadsBuf = l.threads
		a.bufs[a.threadsBuf.Name] = a.threadsBuf
		a.resync()
		a.root, a.cur, a.pane = l.root, l.cur, l.pane
		for _, w := range a.root.windows() {
			if _, known := a.threads[w.Buf.Thread]; w.Buf.Kind == KindChat && !known {
				w.show(a.lastBuf())
			}
		}
		if !slices.Contains(a.root.windows(), a.cur) {
			a.cur = a.root.windows()[0]
		}
		a.mode = modeNormal
		return
	}
	a.threadsBuf = newBuffer("neoharness://"+name+"/threads", KindThreads)
	a.bufs[a.threadsBuf.Name] = a.threadsBuf
	a.resync()

	a.pane = nil
	a.cur = newWindow(a.lastBuf())
	a.root = leaf(a.cur, 1)
	a.mode = modeNormal
}

// lastThread is the open session that moved last, or else the last resolved
// one; empty when the project has none. A coordinator nobody wrote to is
// not what the person worked in.
func (a *App) lastThread() string {
	better := func(v, than model.ThreadView) bool {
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
		if last == "" || better(a.threads[n], a.threads[last]) {
			last = n
		}
	}
	return last
}

// unused says a session is a coordinator with an empty chat.
func (a *App) unused(v model.ThreadView) bool {
	return v.Role == model.RoleCoordinator && len(a.chat(v.Name).blocks) == 0
}

// lastBuf is the chat of lastThread, or the list when there is no session.
func (a *App) lastBuf() *Buffer {
	if n := a.lastThread(); n != "" {
		return a.chat(n)
	}
	return a.threadsBuf
}

func (a *App) windowOf(thread string) *Window {
	for _, w := range a.root.windows() {
		if w.Buf.Kind == KindChat && w.Buf.Thread == thread {
			return w
		}
	}
	return nil
}

func (a *App) knownThread(name string) bool {
	if a.workspace == "" {
		return false
	}
	if _, ok := a.threads[name]; !ok {
		a.notify("no thread "+name, a.th.Alert)
		return false
	}
	return true
}

// toPane shows a buffer in the threads pane on the right and focuses it. If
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

// showList opens the threads list in the pane.
func (a *App) showList() {
	if a.workspace == "" {
		a.pickWorkspaces()
		return
	}
	for _, w := range a.root.windows() {
		if w.Buf == a.threadsBuf {
			a.cur = w
			return
		}
	}
	// The list gets a column of its own, as a file tree does, so it never
	// takes the place of a thread you read.
	if a.pane != nil && a.pane.Buf != a.threadsBuf {
		a.pane = nil
	}
	a.toPane(a.threadsBuf)
	a.cur.Follow = false
}

// paneThread opens a thread in the pane.
func (a *App) paneThread(name string) {
	if a.knownThread(name) {
		a.toPane(a.chat(name))
	}
}

// splitThread opens a thread in a new split of the current window: right
// of it (vert) or above it.
func (a *App) splitThread(name string, vert bool) {
	if a.knownThread(name) {
		a.splitCur(vert, a.chat(name))
	}
}

// showThread focuses the window that shows a thread, or shows the thread in
// the current window, as :b does.
func (a *App) showThread(name string) {
	if !a.knownThread(name) {
		return
	}
	if w := a.windowOf(name); w != nil {
		a.cur = w
		return
	}
	a.cur.show(a.chat(name))
}

// leaveList says the thread opens in a.cur: from the board it does, the
// thread takes the list's place, beside the coordinator, and <C-o> brings
// the list back.
func (a *App) leaveList() bool {
	return a.cur.Buf.Kind == KindThreads
}

// openArtifact shows an artifact in the current window, as gf opens a file;
// <C-o> goes back.
func (a *App) openArtifact(name string) { a.openDoc(a.workspace, name) }

// openDoc shows a document of a workspace, or of the hub's scope, in the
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
		a.notify("no link under the cursor", a.th.Fg3)
		return
	}
	open := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		open = "open"
	case "windows":
		open = "explorer"
	}
	if err := a.openURL(open, url); err != nil {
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

func (a *App) renderWorkspaces() {
	th := a.th
	lines := []Line{
		{},
		{Prefix: []Span{{"  ", th.Fg}}, Spans: []Span{{"neoharness", th.Accent.Bold(true)}}},
		{},
		{Prefix: []Span{{"  ", th.Fg}}, Spans: []Span{{"workspaces", th.Fg3}}},
	}
	nameW, pinW := 8, 10
	for _, p := range a.workspaces {
		nameW = max(nameW, width(p.Name))
		pinW = max(pinW, width(displayPin(p.Pin)))
	}
	pinW = min(pinW, 40)
	for _, p := range a.workspaces {
		spans := []Span{
			{pad(p.Name, nameW+3), th.Fg},
			{pad(truncate(displayPin(p.Pin), pinW), pinW+3), th.Fg3},
		}
		spans = append(spans, a.countSpans(p)...)
		lines = append(lines, Line{Prefix: []Span{{"  ", th.Fg}}, Spans: spans, Item: p.Name})
	}
	if len(a.workspaces) == 0 {
		lines = append(lines, Line{Prefix: []Span{{"  ", th.Fg}}, Spans: []Span{{":new <name> [folder]", th.Fg3}}})
	}
	a.workspacesBuf.SetLines(lines)
}

// wakeLabel says when an idle thread wakes, if it asked to be woken. A
// passed time says nothing: the hub clears it when the wake-up comes.
func wakeLabel(v model.ThreadView) string {
	if v.State != model.StateIdle || !v.WakeAt.After(time.Now()) {
		return ""
	}
	return "wakes at " + v.WakeAt.Local().Format("15:04")
}

func displayPin(pin string) string {
	if pin == "" {
		return "not pinned"
	}
	return shortHome(pin)
}

// countSpans counts a workspace's open threads, most urgent first, and the
// coordinator only when it waits or runs. With none open it says when the
// workspace was last used.
func (a *App) countSpans(p model.WorkspaceView) []Span {
	th := a.th
	n := maps.Clone(p.Counts)
	if n == nil {
		n = map[model.State]int{}
	}
	switch {
	case p.Coordinator == model.StateWaiting || p.Notices > 0:
		n[model.StateWaiting]++
	case p.Coordinator == model.StateRunning:
		n[model.StateRunning]++
	}
	var out []Span
	for _, s := range []model.State{model.StateWaiting, model.StateFailed, model.StateRunning, model.StateBackground, model.StateIdle} {
		if n[s] == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, Span{" · ", th.Fg3})
		}
		st := th.Fg3
		if s == model.StateWaiting || s == model.StateFailed {
			st = th.state(s)
		}
		out = append(out, Span{fmt.Sprintf("%s %d %s", a.glyph(s), n[s], stateLabel(s)), st})
	}
	if len(out) == 0 && !p.LastUsed.IsZero() {
		when := ago(a.now().Sub(p.LastUsed))
		if when != "now" {
			when += " ago"
		}
		out = append(out, Span{when, th.Fg3})
	}
	return out
}

// resolvedRow is the Item of the row that folds the resolved threads. A
// thread name cannot hold a NUL.
const resolvedRow = "\x00resolved"

// queuedRow starts the Item of a queued message's rows, then when it was
// queued: <CR> on one sends the queue now, x or dd takes it back.
const queuedRow = "\x00queued"

// todoRow is the Item of the rows of the todo list above the prompt.
const todoRow = "\x00todo"

// recapRow is the Item of the recap's rows in the prompt dock.
const recapRow = "\x00recap"

func (a *App) renderThreads() {
	if a.threadsBuf == nil {
		return
	}
	th := a.th
	// The coordinator is not a thread; <leader>c goes to it.
	names := a.listOrder()
	nameW := 0
	for _, n := range names {
		nameW = max(nameW, width(n))
	}
	shown := map[string]bool{}
	if a.root != nil {
		for _, w := range a.root.windows() {
			if w.Buf.Kind == KindChat {
				shown[w.Buf.Thread] = true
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
		v := a.threads[n]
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
		// What a waiting thread needs, to read without opening it.
		var need []Span
		if v.State == model.StateWaiting {
			switch {
			case v.Permission != nil:
				need = []Span{{"permission · " + v.Permission.Tool, th.Wait}, {"  " + flatten(v.Permission.Detail), th.Fg}}
			case v.Waiting == "paused":
				need = []Span{{"paused", th.Wait}, {"  write to continue", th.Fg3}}
			default:
				first, _, _ := strings.Cut(plain(v.Waiting), "\n")
				need = []Span{{"question", th.Wait}, {"  " + first, th.Fg}}
			}
		}
		if need == nil && len(v.Todos) > 0 {
			need = todoProgress(v.Todos, th)
		}
		if need != nil {
			out = append(out, Line{Prefix: []Span{{"   ", th.Fg}}, Spans: need, Item: n, Tint: tint(n)})
		}
		return out
	}
	row := func(n string) Line { return rows(n)[0] }
	// A row changes group only when the person is not on the board or the
	// command line; then it settles with a tint.
	hold := a.mode == modeCommand || a.cur != nil && a.cur.Buf.Kind == KindThreads
	group := func(s model.State) model.State {
		if s == "" {
			return model.StateIdle
		}
		return s
	}
	groups := map[model.State][]string{}
	for _, n := range names {
		s := a.threads[n].State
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
		lines = []Line{{Prefix: []Span{{" ", th.Fg}}, Spans: []Span{{"no threads yet", th.Fg3}}}}
	}
	a.threadsBuf.SetLines(lines)
}

// boardWin is the window that shows the board, nil when it is closed.
func (a *App) boardWin() *Window {
	if a.root == nil {
		return nil
	}
	for _, w := range a.root.windows() {
		if w.Buf.Kind == KindThreads {
			return w
		}
	}
	return nil
}

// settle is how long a board row that changed group keeps its tint.
const settle = 1500 * time.Millisecond

// hover shows the last reply of the thread on the cursor's board row, as
// Vim's K shows what is under the cursor.
func (a *App) hover() {
	n := a.line(a.cur).Item
	v, ok := a.threads[n]
	if a.cur.Buf.Kind != KindThreads || !ok {
		return
	}
	if v.Reply == "" {
		a.notify(n+": no reply yet", a.th.Fg3)
		return
	}
	a.notify(n+": "+flatten(v.Reply), a.th.Fg2)
}

// listOrder is the threads in display order: open ones by age, resolved last.
// The coordinator is left out; callers that want it put it first.
func (a *App) listOrder() []string {
	var open, done []string
	for _, n := range a.order {
		if n == model.Coordinator {
			continue
		}
		if a.threads[n].State == model.StateResolved {
			done = append(done, n)
		} else {
			open = append(open, n)
		}
	}
	return append(open, done...)
}

// allThreads is listOrder with the coordinator first, when there is one.
func (a *App) allThreads() []string {
	if _, ok := a.threads[model.Coordinator]; ok {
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

// keyAfterAway shows the recap at the first key after a long pause, for a
// terminal that sends no focus events: tmux may report focus once and
// never again. It says whether the key brought the person back.
func (a *App) keyAfterAway() bool {
	now := a.now()
	back := !a.lastKey.IsZero() && now.Sub(a.lastKey) >= model.RecapAway
	if back {
		a.cameBack()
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
	if !a.blurAt.IsZero() && a.now().Sub(a.blurAt) >= model.RecapAway {
		a.cameBack()
	}
	// The person is here now; their next key is not a second return.
	a.blurAt, a.lastKey = time.Time{}, a.now()
}

// cameBack opens the recap card of each chat with a recap the person has not
// closed, and the card of how all the work stands and what is next. ]q
// starts again at the top, so one key goes to what the card names.
func (a *App) cameBack() {
	a.waitAt = ""
	if lines := a.backLines(); len(lines) > 0 {
		a.backShown = true
		for _, l := range lines {
			a.logMessage(spansText(l), a.th.Fg2)
		}
	}
	for n, v := range a.threads {
		if k := a.recapKey(n); v.Recap != "" && v.RecapAt.After(a.recapSeen[k]) {
			a.recapOpen[k] = true
		}
	}
}

func (a *App) recapKey(thread string) string { return a.workspace + "/" + thread }

// openRecap shows the recap card of the chat in the window, as :recap asks.
func (a *App) openRecap() {
	b := a.cur.Buf
	v, ok := a.threads[b.Thread]
	switch {
	case b.Kind != KindChat || !ok || v.Recap == "":
		a.notify("no recap yet", a.th.Fg3)
	case v.State == model.StateRunning:
		a.notify("no recap while a turn runs", a.th.Fg3)
	default:
		a.recapOpen[a.recapKey(b.Thread)] = true
	}
}

// closeRecap closes a chat's recap card; it opens again only for a newer
// recap.
func (a *App) closeRecap(thread string) {
	k := a.recapKey(thread)
	delete(a.recapOpen, k)
	a.recapSeen[k] = a.threads[thread].RecapAt
}
