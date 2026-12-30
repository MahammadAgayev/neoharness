package tui

import (
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

const historyTail = 2000

type chatHistory struct {
	loaded  bool
	failed  bool
	request *historyRequest
	offset  int64
	live    []protocol.Event
}

type historyRequest struct{ buf *Buffer }

type evHistory struct {
	request *historyRequest
	events  []protocol.Event
	err     error
}

func (evHistory) When() time.Time { return time.Now() }

func (a *App) fetchHistory(b *Buffer) {
	if b.Chat().history.loaded || b.Chat().history.failed || b.Chat().history.request != nil {
		return
	}
	req := &historyRequest{buf: b}
	b.Chat().history.request = req
	c, workspace, session := a.c, b.Workspace, b.Session
	a.readHistory(func() evHistory {
		events, err := c.Events(workspace, session, historyTail)
		return evHistory{request: req, events: events, err: err}
	})
}

func (a *App) setHistory(e evHistory) bool {
	b := e.request.buf
	c := b.Chat()
	if b.Workspace != a.workspace || a.bufs[b.Name] != b || c.history.request != e.request {
		return false
	}
	c.history.request = nil
	if e.err != nil {
		c.history.failed = true
		a.notify(e.err.Error(), a.th.Alert)
		return true
	}
	c.setHistory(e.events, a.sessions[b.Session].State == protocol.StateRunning)
	for id := range c.children {
		a.refreshSubagent(b.Session, id)
	}
	a.dirty = true
	return true
}

// setHistory puts the events of the file before what came while it was read.
func (b *Chat) setHistory(events []protocol.Event, running bool) {
	h := &b.history
	h.loaded = true
	live := h.live
	h.live = nil
	b.blocks, b.children, b.turnFrom = nil, nil, time.Time{}
	b.resetChatLayout()
	stream, grew := b.stream, b.grew
	h.offset = 0
	for _, ev := range events {
		b.AddEvent(ev)
		h.offset = max(h.offset, ev.Offset)
	}
	for _, ev := range live {
		b.addLiveEvent(ev)
	}
	b.settle(running)
	b.SetStream(stream)
	b.grew = grew
}

// An event in the file snapshot can still be on its way through the stream.
func (b *Chat) addLiveEvent(ev protocol.Event) {
	if ev.Offset > 0 && ev.Offset <= b.history.offset {
		if ev.Kind == protocol.EventText && ev.Parent == "" {
			b.SetStream("")
		}
		return
	}
	if !b.history.loaded {
		if len(b.history.live) == historyTail {
			b.history.live = b.history.live[1:]
		}
		b.history.live = append(b.history.live, ev)
	}
	b.AddEvent(ev)
	b.history.offset = max(b.history.offset, ev.Offset)
}
