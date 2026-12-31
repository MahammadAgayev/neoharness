package tui

import (
	"errors"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func simulated(t *testing.T) (*Screen, tcell.SimulationScreen) {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	return New(sim), sim
}

func TestTheScreenIsDrawnInFullAfterAProgram(t *testing.T) {
	s, _ := simulated(t)
	defer s.Close()
	s.Clear()
	s.Show()
	failed := errors.New("exit 1")
	if err := s.Aside(func() error { return failed }); err != failed {
		t.Fatalf("Aside gave %v, want the program's error", err)
	}
	if s.last != nil {
		t.Error("the screen is not drawn again in full after the program")
	}
}

func TestPostWaitsForTheLoopAndEndsWithTheScreen(t *testing.T) {
	s, _ := simulated(t)
	const n = 1000
	go func() {
		for i := range n {
			s.Post(tcell.NewEventInterrupt(i))
		}
	}()
	for i := 0; i < n; {
		if ev, ok := s.Poll().(*tcell.EventInterrupt); ok {
			if ev.Data() != i {
				t.Fatalf("event %v came at place %d", ev.Data(), i)
			}
			i++
		}
	}
	ended := make(chan bool)
	go func() {
		for range n {
			s.Post(tcell.NewEventInterrupt(nil))
		}
		close(ended)
	}()
	s.Close()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("Post still waits after the screen closed")
	}
}

// A key typed before a timer went off is handled before it, or <C-w>v after a
// slow moment would lose its <C-w>.
func TestEventsComeInTheOrderTheyHappened(t *testing.T) {
	s, sim := simulated(t)
	defer s.Close()
	for i := range 100 {
		sim.InjectKey(tcell.KeyRune, 'v', tcell.ModNone)
		for len(s.events) == 0 {
			time.Sleep(10 * time.Microsecond)
		}
		s.Post(tcell.NewEventInterrupt(nil))
		for {
			ev := s.Poll()
			if _, resize := ev.(*tcell.EventResize); resize {
				continue
			}
			if _, key := ev.(*tcell.EventKey); !key {
				t.Fatalf("round %d: %T came before the key", i, ev)
			}
			break
		}
		s.Poll()
	}
}
