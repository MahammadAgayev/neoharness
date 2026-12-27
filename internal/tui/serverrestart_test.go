package tui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestANewerBinaryRestartsTheServerOnceTheTurnsEnd(t *testing.T) {
	h := start(t)
	var restarts atomic.Int32
	h.a.server = Server{Restart: func() error { restarts.Add(1); return nil }, Version: func() string { return "new1111" }}
	h.srv.version = "old0000"
	h.a.workspaces = []protocol.WorkspaceView{{Name: "demo", Counts: map[protocol.State]int{protocol.StateRunning: 1}}}
	h.a.handle(evResync{})
	h.a.draw()
	if !strings.Contains(h.screen(), "restarts when the turns end") {
		t.Fatalf("a running turn should hold the restart and say so:\n%s", h.screen())
	}
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 0 {
		t.Fatal("the server restarted while a turn ran")
	}
	idle := protocol.WorkspaceView{Name: "demo", Counts: map[protocol.State]int{protocol.StateIdle: 1}}
	h.a.handle(evUpdate{protocol.Update{Kind: protocol.UpdateWorkspace, Workspace: "demo", Summary: &idle}})
	for end := time.Now().Add(time.Second); restarts.Load() == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if restarts.Load() != 1 {
		t.Fatalf("restarts = %d, want 1 once the turn ended", restarts.Load())
	}
	// The same version again: nothing to do.
	h.srv.version = "new1111"
	h.a.handle(evResync{})
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 1 {
		t.Fatal("a server of this version restarted")
	}
}

// A TUI opened before an update runs the old binary, but Restart starts the
// new one on disk. Comparing the server with the TUI's own build restarted the
// server every second, without end.
func TestAnOldTUIRestartsTheServerOnceOnTheBinaryOnDisk(t *testing.T) {
	h := start(t)
	var restarts atomic.Int32
	h.a.server = Server{Restart: func() error { restarts.Add(1); return nil }, Version: func() string { return "new1111" }}
	h.srv.version = "old0000"
	h.srv.workspaces = []protocol.WorkspaceView{{Name: "demo", Counts: map[protocol.State]int{protocol.StateIdle: 1}}}
	h.a.handle(evResync{})
	for end := time.Now().Add(time.Second); restarts.Load() == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if restarts.Load() != 1 {
		t.Fatalf("restarts = %d, want 1 for a server older than the binary on disk", restarts.Load())
	}
	h.srv.version = "new1111"
	h.a.handle(evResync{})
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 1 {
		t.Fatalf("restarts = %d, want 1: the server runs the binary on disk", restarts.Load())
	}
}

func TestServerRestartAsksWhileTurnsRun(t *testing.T) {
	h := start(t)
	var restarts atomic.Int32
	h.a.server = Server{Restart: func() error { restarts.Add(1); return nil }}
	h.a.workspaces = []protocol.WorkspaceView{{Name: "demo", Counts: map[protocol.State]int{protocol.StateRunning: 1}}}
	h.press(":server restart", "<CR>")
	if !strings.Contains(h.screen(), "the running turn stops with the server") {
		t.Fatalf("screen:\n%s", h.screen())
	}
	h.press("y")
	for end := time.Now().Add(time.Second); restarts.Load() == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if restarts.Load() != 1 {
		t.Fatal(":server restart and y should restart the server")
	}
}

// TestBackgroundWorkHoldsTheRestart: a restart ends the agent's background
// work as it ends a turn.
func TestBackgroundWorkHoldsTheRestart(t *testing.T) {
	h := start(t)
	var restarts atomic.Int32
	h.a.server = Server{Restart: func() error { restarts.Add(1); return nil }, Version: func() string { return "new1111" }}
	h.srv.version = "old0000"
	h.a.workspaces = []protocol.WorkspaceView{{Name: "demo", Counts: map[protocol.State]int{protocol.StateBackground: 1}}}
	h.a.handle(evResync{})
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 0 {
		t.Fatal("the server restarted while background work ran")
	}
}

// A turn that waits for a permission is not "running", but a restart cuts it.
func TestATurnThatWaitsForAPermissionHoldsTheRestart(t *testing.T) {
	h := start(t)
	var restarts atomic.Int32
	h.a.server = Server{Restart: func() error { restarts.Add(1); return nil }, Version: func() string { return "new1111" }}
	h.srv.version = "old0000"
	h.a.workspaces = []protocol.WorkspaceView{{Name: "demo", Counts: map[protocol.State]int{protocol.StateWaiting: 1}, Live: 1}}
	h.a.checkVersion()
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 0 {
		t.Fatal("the server restarted under a permission card")
	}
}
