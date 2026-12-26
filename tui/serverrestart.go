package tui

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// checkVersion compares the server with this binary on connect. After an update
// the server still runs the old one: it restarts on the new one as soon as no
// turn runs, so an update cuts no turn.
func (a *App) checkVersion() {
	a.newer = ""
	if a.server.Version == nil || a.server.Restart == nil {
		return
	}
	info, err := a.c.Info()
	disk := a.server.Version()
	if err != nil || info.Version == "" || disk == "" || info.Version == disk {
		return
	}
	a.newer = disk
	if a.running() > 0 {
		a.notify("this neoharness is newer than the server; it restarts when the turns end", a.th.Fg3)
	}
	a.restartWhenIdle()
}

func (a *App) running() int {
	n := 0
	for _, w := range a.workspaces {
		live := w.Counts[model.StateRunning] + w.Counts[model.StateBackground]
		if w.Coordinator == model.StateRunning {
			live++
		}
		// An older server does not send Live.
		n += max(live, w.Live)
	}
	return n
}

func (a *App) restartWhenIdle() {
	if a.newer == "" || a.running() > 0 {
		return
	}
	a.newer = ""
	a.restartServer("the server restarts on this neoharness")
}

// restartServer restarts the server in the background; the update stream comes
// back by itself once the new server answers.
func (a *App) restartServer(why string) {
	a.notify(why, a.th.Fg3)
	go func() {
		if err := a.server.Restart(); err != nil {
			_ = a.s.PostEvent(evError{"the server did not restart: " + err.Error()})
		}
	}()
}

// askRestartServer restarts the server, after a yes when turns run: they stop.
func (a *App) askRestartServer() {
	if a.server.Restart == nil {
		a.notify("this neoharness cannot restart the server", a.th.Alert)
		return
	}
	n := a.running()
	if n == 0 {
		a.restartServer("restarting the server")
		return
	}
	turns := fmt.Sprintf("%d running turns stop", n)
	if n == 1 {
		turns = "the running turn stops"
	}
	a.notice, a.noticeSt = turns+" with the server. restart it? y/n", a.th.Wait
	a.confirm = func() { a.restartServer("restarting the server") }
}
