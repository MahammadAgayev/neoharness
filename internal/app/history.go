package app

import (
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

const historyTail = 2000

type evHistory struct {
	buf    *buffers.Buffer
	read   *buffers.HistoryRead
	events []protocol.Event
	err    error
}

func (evHistory) When() time.Time { return time.Now() }

func (a *App) fetchHistory(b *buffers.Buffer) {
	read := b.Chat().StartHistory()
	if read == nil {
		return
	}
	c, workspace, session := a.srv.Client, b.Workspace, b.Session
	a.readHistory(func() evHistory {
		events, err := c.Events(workspace, session, historyTail)
		return evHistory{buf: b, read: read, events: events, err: err}
	})
}

func (a *App) setHistory(e evHistory) bool {
	b := e.buf
	c := b.Chat()
	if b.Workspace != a.srv.workspace || a.bufs[b.Name] != b || !c.EndHistory(e.read, e.events, e.err, a.srv.sessions[b.Session].State == protocol.StateRunning) {
		return false
	}
	if e.err != nil {
		a.notify(e.err.Error(), a.th.Alert)
		return true
	}
	for _, id := range c.SubagentIDs() {
		a.refreshSubagent(b.Session, id)
	}
	a.sched.dirty = true
	return true
}
