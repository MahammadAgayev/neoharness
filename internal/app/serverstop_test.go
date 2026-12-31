package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

// goneServer is a server whose update stream ends once, with or without a stopped
// update, and then does not answer.
type goneServer struct {
	*fakeClient
	stopped bool
	calls   atomic.Int32
}

func (g *goneServer) Updates(ctx context.Context) (<-chan protocol.Update, error) {
	if g.calls.Add(1) > 1 {
		return nil, errors.New("no server")
	}
	ch := make(chan protocol.Update, 1)
	if g.stopped {
		ch <- protocol.Update{Kind: protocol.UpdateStopped}
	}
	close(ch)
	return ch, nil
}

func listenUntilGone(t *testing.T, stopped bool) (restarts int32, screen string) {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	s.SetSize(120, 36)
	g := &goneServer{fakeClient: newFake(), stopped: stopped}
	a := newApp(tui.New(s), g)
	var n atomic.Int32
	a.srv.proc.Start = func() error { n.Add(1); return errors.New("no server") }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.listen(ctx)
	for deadline := time.Now().Add(3 * time.Second); g.calls.Load() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("listen did not try again")
		}
	}
	for a.s.Pending() {
		a.handle(a.s.Poll())
	}
	a.draw()
	h := &neoharness{t: t, a: a, s: s, srv: g.fakeClient}
	return n.Load(), h.screen()
}

func TestStoppedServerIsNotStartedAgain(t *testing.T) {
	restarts, screen := listenUntilGone(t, true)
	if restarts != 0 {
		t.Fatalf("a server stopped on purpose was started again %d times", restarts)
	}
	if !strings.Contains(screen, "the server stopped") {
		t.Fatalf("screen does not say the server stopped:\n%s", screen)
	}
}

func TestLostServerIsStartedAgain(t *testing.T) {
	restarts, screen := listenUntilGone(t, false)
	if restarts == 0 {
		t.Fatal("a server that went away by itself should be started again")
	}
	if !strings.Contains(screen, "lost the server") {
		t.Fatalf("screen does not say the server was lost:\n%s", screen)
	}
}
