package app

import (
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// exCmd is a `:` command. exec runs it, and completion and the :help test
// read the same table, so a command cannot be in one and not the others.
type exCmd struct {
	// Names are completed and documented; Abbrev are accepted too, as Vim
	// accepts :cope for :copen. The first name is the command's own.
	Names, Abbrev []string
	// Bang says name! is a command too; the call's Bang says it was typed.
	Bang bool
	// Project says the command needs an open project.
	Project bool
	Run     func(a *App, c exCall)
}

// exCall is one run of a command: as typed, its words, and the whole line.
type exCall struct {
	Name string
	Bang bool
	Args []string
	Line string
}

// arg is the i-th word after the command, or "".
func (c exCall) arg(i int) string {
	if i < len(c.Args) {
		return c.Args[i]
	}
	return ""
}

// target is the session a command acts on: the one named, the chat's, or
// the row's in the sessions list.
func (a *App) target(c exCall) string {
	if n := c.arg(0); n != "" {
		return n
	}
	switch a.ed.Cur.Buf.Kind {
	case buffers.KindChat:
		return a.ed.Cur.Buf.Session
	case buffers.KindSessions:
		return a.ed.Line(a.ed.Cur).Item
	}
	return ""
}

// exCmds are every `:` command.
func exCmds() []exCmd {
	return []exCmd{
		{Names: []string{"reload"}, Run: func(a *App, _ exCall) { a.reloadConfig() }},
		{Names: []string{"q", "quit", "close"}, Bang: true, Run: func(a *App, c exCall) {
			if c.Bang {
				if e := a.ed.Cur.Buf.Edit(); e != nil && e.Dirty {
					a.dropEdit()
				}
			}
			a.closeCur(c.Bang)
		}},
		{Names: []string{"e", "edit"}, Bang: true, Run: func(a *App, c exCall) {
			edit := a.ed.Cur.Buf.Edit()
			switch {
			case len(c.Args) > 0:
				a.openFile(strings.TrimSpace(c.Line[len(strings.Fields(c.Line)[0]):]), 0)
			case edit == nil:
				a.notify("no file to reload", a.th.Fg3)
			case edit.Dirty && !c.Bang:
				a.notify("no write since the last change · :w saves, :e! drops it", a.th.Wait)
			default:
				a.dropEdit()
			}
		}},
		{Names: []string{"diff"}, Bang: true, Project: true, Run: func(a *App, c exCall) {
			base := c.arg(0)
			if v := a.ed.Cur.Buf.Review(); c.Bang && base == "" && v != nil {
				base = v.Base
			}
			a.openReview(base)
		}},
		{Names: []string{"stage"}, Project: true, Run: func(a *App, _ exCall) { a.openStage() }},
		{Names: []string{"Git"}, Abbrev: []string{"G"}, Run: func(a *App, c exCall) { a.git(strings.Join(c.Args, " ")) }},
		{Names: []string{"diffoff"}, Abbrev: []string{"diffo"}, Run: func(a *App, c exCall) {
			if e := diffOf(a.ed.Cur); e != nil {
				a.closeDiff(e)
			}
		}},
		{Names: []string{"w", "write"}, Bang: true, Run: func(a *App, c exCall) {
			if a.ed.Cur.Buf.Edit() == nil {
				a.notify("nothing to write here", a.th.Fg3)
				return
			}
			a.saveEdit(c.Bang)
		}},
		{Names: []string{"wq", "x"}, Abbrev: []string{"xit"}, Run: func(a *App, c exCall) {
			switch {
			case a.ed.Cur.Buf.Edit() == nil:
				a.notify("nothing to write here", a.th.Fg3)
			case a.saveEdit(false):
				a.closeCur(false)
			}
		}},
		{Names: []string{"qa"}, Abbrev: []string{"qall", "quitall"}, Bang: true, Run: func(a *App, c exCall) { a.quitAll(c.Bang) }},
		{Names: []string{"only"}, Abbrev: []string{"on"}, Run: func(a *App, c exCall) { a.ed.Only() }},
		{Names: []string{"sessions"}, Project: true, Run: func(a *App, _ exCall) { a.showList() }},
		{Names: []string{"setlocal"}, Project: true, Run: func(a *App, c exCall) { a.setLocal(c.Args) }},
		{Names: []string{"open"}, Project: true, Run: (*App).openCmd},
		{Names: []string{"resolve"}, Project: true, Run: func(a *App, c exCall) {
			if err := a.srv.Resolve(a.srv.workspace, a.target(c)); err != nil {
				a.notify(err.Error(), a.th.Alert)
			}
		}},
		{Names: []string{"reopen"}, Project: true, Run: func(a *App, c exCall) {
			if err := a.srv.Reopen(a.srv.workspace, a.target(c)); err != nil {
				a.notify(err.Error(), a.th.Alert)
			}
		}},
		{Names: []string{"stop"}, Project: true, Run: func(a *App, c exCall) { a.stopTurn(a.target(c)) }},
		{Names: []string{"b", "buffer"}, Abbrev: []string{"buf"}, Run: func(a *App, c exCall) {
			if c.arg(0) == "" {
				a.pickBuffers()
			} else if b := a.findBuffer(c.arg(0)); b != nil {
				a.ed.ShowBuf(a.ed.Cur, b)
			} else {
				a.notify("no buffer "+c.arg(0), a.th.Alert)
			}
		}},
		{Names: []string{"ls"}, Abbrev: []string{"buffers"}, Run: func(a *App, c exCall) { a.pickBuffers() }},
		{Names: []string{"cn"}, Abbrev: []string{"cnext"}, Run: func(a *App, c exCall) { a.nextWait(1) }},
		{Names: []string{"cp"}, Abbrev: []string{"cprevious", "cN", "cNext"}, Run: func(a *App, c exCall) { a.nextWait(-1) }},
		{Names: []string{"waits", "copen"}, Abbrev: []string{"cope", "cw", "cwindow"}, Run: func(a *App, c exCall) { a.openWaits() }},
		{Names: []string{"messages"}, Abbrev: []string{"mes"}, Run: func(a *App, c exCall) {
			a.ed.Cur.Show(a.messagesBuf)
			a.ed.Cur.Follow = true
		}},
		{Names: []string{"do"}, Run: func(a *App, c exCall) { a.doCmd(c.Args) }},
		{Names: []string{"image"}, Run: func(a *App, c exCall) {
			a.attachImage(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Line), c.Name)))
		}},
		{Names: []string{"server"}, Run: func(a *App, c exCall) {
			if c.arg(0) != "restart" {
				a.notify("the server commands here: :server restart", a.th.Alert)
				return
			}
			a.askRestartServer()
		}},
		{Names: []string{"vsplit", "split"}, Abbrev: []string{"vs", "sp"}, Run: func(a *App, c exCall) {
			var b *buffers.Buffer
			if c.arg(0) != "" {
				if b = a.findBuffer(c.arg(0)); b == nil {
					a.notify("no buffer "+c.arg(0), a.th.Alert)
					return
				}
			}
			a.ed.SplitCur(c.Name == "vsplit" || c.Name == "vs", b)
		}},
		{Names: []string{"allow"}, Run: func(a *App, c exCall) { a.answer(protocol.Allow, "") }},
		{Names: []string{"always"}, Run: func(a *App, c exCall) { a.answer(protocol.Always, "") }},
		{Names: []string{"deny"}, Run: func(a *App, c exCall) { a.answer(protocol.Deny, strings.Join(c.Args, " ")) }},
		{Names: []string{"help"}, Abbrev: []string{"h"}, Run: func(a *App, c exCall) { a.showHelp() }},
	}
}

// findEx is the command typed as name, with or without a !: ok says it is a
// command, and bangOK that it takes the ! it was typed with.
func findEx(name string) (cmd exCmd, ok, bangOK bool) {
	base, bang := strings.CutSuffix(name, "!")
	for _, c := range exCmds() {
		if slices.Contains(c.Names, base) || slices.Contains(c.Abbrev, base) {
			return c, true, !bang || c.Bang
		}
	}
	return exCmd{}, false, false
}

// exNames are the names :<Tab> completes, sorted.
func exNames() []string {
	var out []string
	for _, c := range exCmds() {
		out = append(out, c.Names...)
	}
	slices.SortFunc(out, func(x, y string) int { return strings.Compare(strings.ToLower(x), strings.ToLower(y)) })
	return out
}

// needProject says whether a project is open, and says so when not.
func (a *App) needProject() bool {
	if a.srv.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return false
	}
	return true
}

// exec runs a `:` command.
func (a *App) exec(line string) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return
	}
	// A plugin can add to a command, as sessions all does.
	if len(fields) > 1 {
		if action, ok := a.plugins.Commands[fields[0]+" "+fields[1]]; ok {
			a.pluginCommand(action, fields[1:])
			return
		}
	}
	action, isAction := a.plugins.Commands[fields[0]]
	if _, isView := a.plugins.Views[fields[0]]; isAction || isView {
		a.pluginCommand(action, fields)
		return
	}
	cmd, ok, bangOK := findEx(fields[0])
	if !ok || !bangOK {
		a.notify("not a command: "+fields[0], a.th.Alert)
		return
	}
	if cmd.Project && !a.needProject() {
		return
	}
	name, bang := strings.CutSuffix(fields[0], "!")
	cmd.Run(a, exCall{Name: name, Bang: bang, Args: fields[1:], Line: line})
}

// pluginCommand runs a plugin's ex command: [session] [KEY=VALUE...]. No
// action opens the plugin's view.
func (a *App) pluginCommand(action string, fields []string) {
	if !a.needProject() {
		return
	}
	words := fields[1:]
	var position []string
	if len(words) != 0 && !strings.Contains(words[0], "=") {
		position, words = words[:1], words[1:]
	}
	session := a.target(exCall{Args: position})
	if action == "" {
		a.openPluginView(fields[0], session)
		return
	}
	if session == "" {
		session = a.srv.lastSession()
	}
	var types map[string]string
	if len(words) != 0 {
		types = a.actionArgs(action)
	}
	args, err := actionargs.Parse(words, types)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.runPluginAction(action, session, args, true, 0)
}

// openCmd is :open <name> [brief]: a new session in the project folder.
func (a *App) openCmd(c exCall) {
	name := c.arg(0)
	if name == "" {
		a.notify("usage: :open <name> [message]", a.th.Fg3)
		return
	}
	brief := strings.Join(c.Args[1:], " ")
	if err := a.srv.OpenSession(a.srv.workspace, name, brief); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	// The view arrives over the update stream; make the session known now
	// so it can be shown at once.
	if _, ok := a.srv.sessions[name]; !ok {
		a.srv.setSession(protocol.SessionView{Name: name, State: protocol.StateIdle})
		a.renderSessions()
	}
	if a.leaveList() || a.pane == nil {
		a.showSession(name)
	} else {
		a.paneSession(name)
	}
	if brief == "" {
		a.ed.Insert('i')
	}
}
