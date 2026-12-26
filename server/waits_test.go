package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

func waitsUpdate(t *testing.T, ch <-chan model.Update, want int) []model.Wait {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case u := <-ch:
			if ws := u.Waits; u.Kind == model.UpdateWaits && len(ws) == want {
				return ws
			}
		case <-timeout:
			t.Fatalf("no waits update with %d items", want)
			return nil
		}
	}
}

// TestTheWaitsListHoldsWhatNeedsYouAcrossWorkspaces: one list, oldest
// first, and an item leaves it only when it is resolved.
func TestTheWaitsListHoldsWhatNeedsYouAcrossWorkspaces(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	ch, stop := h.Subscribe()
	defer stop()
	pinned(t, h, "alpha")
	pinned(t, h, "beta")
	answered := make(chan bool, 1)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "crash") {
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed"}
		}
		ok, _ := h.Permission(ctx, "alpha", model.Coordinator, agent.Permission{Tool: "Bash", Detail: "rm -rf build"})
		answered <- ok
		return agent.Result{Text: "ok"}
	}
	_ = h.Send("alpha", model.User, model.Coordinator, "clean")
	stateIs(t, h, "alpha", model.Coordinator, model.StateWaiting)
	_ = h.Send("beta", model.User, model.Coordinator, "crash")
	stateIs(t, h, "beta", model.Coordinator, model.StateFailed)

	ws := waitsUpdate(t, ch, 2)
	if ws[0].Workspace != "alpha" || ws[0].Kind != model.WaitPermission || ws[0].Text != "Bash: rm -rf build" || ws[0].ID == "" {
		t.Fatalf("first wait = %+v", ws[0])
	}
	if ws[1].Workspace != "beta" || ws[1].Session != model.Coordinator || ws[1].Kind != model.WaitFailed {
		t.Fatalf("second wait = %+v", ws[1])
	}
	if got := h.Waits(); len(got) != 2 || got[0].ID != ws[0].ID {
		t.Fatalf("Waits() = %+v", got)
	}
	if !ws[0].Since.Before(ws[1].Since) {
		t.Fatal("not oldest first")
	}

	// A permission cannot be dismissed: it is answered.
	if err := h.Dismiss("alpha", model.Coordinator, ws[0].ID); err == nil {
		t.Fatal("dismissed a permission")
	}
	_ = h.Answer("alpha", model.Coordinator, ws[0].ID, model.Deny, "")
	<-answered
	if got := waitsUpdate(t, ch, 1); got[0].Kind != model.WaitFailed {
		t.Fatalf("after the answer = %+v", got)
	}
	// A turn that ended well waits for nobody.
	stateIs(t, h, "alpha", model.Coordinator, model.StateIdle)
	if got := h.Waits(); len(got) != 1 {
		t.Fatalf("after the turn = %+v", got)
	}
	f.mu.Lock()
	f.script = nil
	f.mu.Unlock()
	_ = h.Send("beta", model.User, model.Coordinator, "SQLite")
	waitsUpdate(t, ch, 0)
}

// TestFailuresWaitAcrossARestart: a restart loses no failure. It leaves when
// the session runs again or the person dismisses it.
func TestFailuresWaitAcrossARestart(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "crash") {
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed on purpose"}
		}
		return agent.Result{Text: "ok"}
	}}
	cfg := Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "flaky", "crash"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failure to wait", func() bool { return len(h.Waits()) == 1 })
	h.Close()

	h2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h2.Close)
	ws := h2.Waits()
	if len(ws) != 1 || ws[0].Kind != model.WaitFailed || ws[0].Session != "flaky" || !strings.Contains(ws[0].Text, "crashed on purpose") {
		t.Fatalf("waits after the restart = %+v", ws)
	}
	if err := h2.Dismiss("demo", "flaky", ws[0].ID); err != nil {
		t.Fatal(err)
	}
	if ws := h2.Waits(); len(ws) != 0 {
		t.Fatalf("after dismissing the failure = %+v", ws)
	}
	if err := h2.Dismiss("demo", model.Coordinator, "n-nothing"); err == nil {
		t.Fatal("dismissed a wait that does not exist")
	}

	// A failure also leaves when the session runs again and ends well.
	_ = h2.Send("demo", model.User, "flaky", "crash again")
	eventually(t, "the second failure", func() bool { return len(h2.Waits()) == 1 })
	_ = h2.Send("demo", model.User, "flaky", "now work")
	eventually(t, "the failure to clear", func() bool { return len(h2.Waits()) == 0 })
}

// TestAFailedTurnLeavesTheSessionFailed: a session whose last turn failed
// shows so, the coordinator too, until the person dismisses it or the
// session runs again.
func TestAFailedTurnLeavesTheSessionFailed(t *testing.T) {
	f := &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "crash") {
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed on purpose"}
		}
		return agent.Result{Text: "ok"}
	}}
	h := newHub(t, f)
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", model.Coordinator, "flaky", "crash"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "flaky", model.StateFailed)
	if err := h.Dismiss("demo", "flaky", "failed"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "flaky", model.StateIdle)

	_ = h.Send("demo", model.User, "flaky", "crash again")
	stateIs(t, h, "demo", "flaky", model.StateFailed)
	if c := workspaceView(t, h, "demo").Counts[model.StateFailed]; c != 1 {
		t.Fatalf("failed count = %d", c)
	}
	_ = h.Send("demo", model.User, "flaky", "now work")
	stateIs(t, h, "demo", "flaky", model.StateIdle)

	_ = h.Send("demo", model.User, model.Coordinator, "crash")
	stateIs(t, h, "demo", model.Coordinator, model.StateFailed)
}
