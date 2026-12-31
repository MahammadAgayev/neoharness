package buffers

import (
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// chatHistory is how far the older part of a transcript is: it is read from
// the server only when a window shows the chat.
type chatHistory struct {
	loaded bool
	failed bool
	read   *HistoryRead
	offset int64
	live   []protocol.Event
}

// maxLive is how many events of the stream wait for the history.
const maxLive = 2000

// HistoryRead is one read of the older part, so a late answer to a read that
// was dropped changes nothing.
type HistoryRead struct{ _ byte }

// StartHistory says that the caller reads the older part now; nil when there
// is nothing to read, or a read runs.
func (b *Chat) StartHistory() *HistoryRead {
	h := &b.history
	if h.loaded || h.failed || h.read != nil {
		return nil
	}
	h.read = &HistoryRead{}
	return h.read
}

// EndHistory is the answer to a read; false when it is not the one that runs.
func (b *Chat) EndHistory(read *HistoryRead, events []protocol.Event, err error, running bool) bool {
	if b.history.read != read {
		return false
	}
	b.history.read = nil
	if err != nil {
		b.history.failed = true
		return true
	}
	b.setHistory(events, running)
	return true
}

// DropHistory forgets what was read and the reply that streams: the
// connection to the server is new.
func (b *Chat) DropHistory() {
	b.history = chatHistory{}
	b.SetStream("")
}

// RetryHistory lets a read that failed run again.
func (b *Chat) RetryHistory() { b.history.failed = false }

// Loading says the older part is on its way, Loaded that it is there.
func (b *Chat) Loading() bool { return b.history.read != nil }
func (b *Chat) Loaded() bool  { return b.history.loaded }

// setHistory puts the events of the file before what came while it was read.
func (b *Chat) setHistory(events []protocol.Event, running bool) {
	h := &b.history
	h.loaded = true
	live := h.live
	h.live = nil
	b.blocks, b.children, b.turnFrom = nil, nil, time.Time{}
	b.resetChatLayout()
	stream, grew := b.stream, b.Grew
	h.offset = 0
	for _, ev := range events {
		b.AddEvent(ev)
		h.offset = max(h.offset, ev.Offset)
	}
	for _, ev := range live {
		b.AddLiveEvent(ev)
	}
	b.settle(running)
	b.SetStream(stream)
	b.Grew = grew
}

// AddLiveEvent adds an event of the stream. One that the history had already
// can still be on its way.
func (b *Chat) AddLiveEvent(ev protocol.Event) {
	if ev.Offset > 0 && ev.Offset <= b.history.offset {
		if ev.Kind == protocol.EventText && ev.Parent == "" {
			b.SetStream("")
		}
		return
	}
	if !b.history.loaded {
		if len(b.history.live) == maxLive {
			b.history.live = b.history.live[1:]
		}
		b.history.live = append(b.history.live, ev)
	}
	b.AddEvent(ev)
	b.history.offset = max(b.history.offset, ev.Offset)
}
