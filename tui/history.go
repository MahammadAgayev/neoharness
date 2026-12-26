package tui

import (
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

const historyTail = 2000

type chatHistory struct {
	loaded  bool
	failed  bool
	request *historyRequest
	offset  int64
	live    []model.Event
}

type historyRequest struct{ buf *Buffer }

type evHistory struct {
	request *historyRequest
	events  []model.Event
	err     error
}

func (evHistory) When() time.Time { return time.Now() }

func (a *App) fetchHistory(b *Buffer) {
	if b.history.loaded || b.history.failed || b.history.request != nil {
		return
	}
	req := &historyRequest{buf: b}
	b.history.request = req
	c, workspace, session := a.c, b.Workspace, b.Session
	a.readHistory(func() evHistory {
		events, err := c.Events(workspace, session, historyTail)
		return evHistory{request: req, events: events, err: err}
	})
}

func (a *App) setHistory(e evHistory) bool {
	b := e.request.buf
	h := &b.history
	if b.Workspace != a.workspace || a.bufs[b.Name] != b || h.request != e.request {
		return false
	}
	h.request = nil
	if e.err != nil {
		h.failed = true
		a.notify(e.err.Error(), a.th.Alert)
		return true
	}
	h.loaded = true
	live := h.live
	h.live = nil
	b.blocks, b.children, b.turnFrom = nil, nil, time.Time{}
	b.resetChatLayout()
	stream, grew, todoPast := b.stream, b.grew, b.todoPast
	h.offset = 0
	for _, ev := range e.events {
		b.AddEvent(ev)
		h.offset = max(h.offset, ev.Offset)
	}
	for _, ev := range live {
		b.addLiveEvent(ev)
	}
	v := a.sessions[b.Session]
	b.settle(v.State == model.StateRunning)
	b.SetStream(stream)
	b.grew, b.todoPast = grew, todoPast
	for id := range b.children {
		a.refreshSubagent(b.Session, id)
	}
	a.dirty = true
	return true
}

// An event in the file snapshot can still be on its way through the stream.
func (b *Buffer) addLiveEvent(ev model.Event) {
	if ev.Offset > 0 && ev.Offset <= b.history.offset {
		if ev.Kind == model.EventText && ev.Parent == "" {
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
