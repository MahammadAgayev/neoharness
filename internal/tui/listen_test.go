package tui

import (
	"context"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// streaming is a server that sends the updates in ch.
type streaming struct {
	*fakeClient
	ch chan protocol.Update
}

func (s streaming) Updates(context.Context) (<-chan protocol.Update, error) { return s.ch, nil }

func TestABusyScreenLosesNoUpdate(t *testing.T) {
	h := start(t)
	const n = 1000
	ch := make(chan protocol.Update, n)
	for range n {
		ch <- protocol.Update{Kind: protocol.UpdateNotice}
	}
	h.a.c = streaming{h.srv, ch}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.a.listen(ctx)
	// The loop is busy until every update that will be dropped is dropped.
	time.Sleep(50 * time.Millisecond)
	got := 0
	for deadline := time.Now().Add(2 * time.Second); got < n && time.Now().Before(deadline); {
		if !h.s.HasPendingEvent() {
			time.Sleep(time.Millisecond)
			continue
		}
		if _, ok := h.s.PollEvent().(evUpdate); ok {
			got++
		}
	}
	if got != n {
		t.Fatalf("the TUI got %d of %d updates", got, n)
	}
}
