package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// TestRotateJournalDropsWhatIsOld: an entry goes when it is older than
// journalKeep, unless what is open rests on it; and the journal
// never holds more than journalMax.
func TestRotateJournalDropsWhatIsOld(t *testing.T) {
	now := time.Now()
	old := now.Add(-journalKeep - time.Hour)
	items := []protocol.JournalEntry{
		{Seq: 1, At: old, Kind: protocol.JournalTurn},   // old: goes
		{Seq: 4, At: now, Kind: protocol.JournalTurn},   // too new: stays
		{Seq: 5, At: old, Kind: protocol.JournalFailed}, // still open: stays
	}
	live := map[int64]bool{5: true}
	var seqs []int64
	for _, it := range rotateJournal(items, live, now, 10) {
		seqs = append(seqs, it.Seq)
	}
	if !slices.Equal(seqs, []int64{4, 5}) {
		t.Fatalf("kept %v", seqs)
	}
	items = append(items, protocol.JournalEntry{Seq: 6, At: now, Kind: protocol.JournalTurn})
	got := rotateJournal(items, live, now, 2)
	if len(got) != 2 || got[0].Seq != 5 || got[1].Seq != 6 {
		t.Fatalf("the cap keeps the newest and the live: %+v", got)
	}
}

// TestTheJournalKeepsWhatHappens: what happens to a session that matters
// outside its chat is in its workspace's journal, in order.
func TestTheJournalKeepsWhatHappens(t *testing.T) {
	f := &fake{}
	h := newServer(t, f)
	asked := make(chan bool, 1)
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "run tests") {
			ok, _ := h.Permission(ctx, "demo", "api", agent.Permission{Tool: "Bash", Detail: "go test ./..."})
			asked <- ok
			return agent.Result{Text: "Tests pass.", Tools: 1}
		}
		return agent.Result{Text: "ok"}
	}
	pinned(t, h, "demo")
	if err := h.OpenSession("demo", firstSession, "api", "run tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", protocol.StateWaiting)
	if live := workspaceView(t, h, "demo").Live; live != 1 {
		t.Fatalf("live = %d; the turn that waits for a permission runs", live)
	}
	v := view(t, h, "demo", "api")
	if err := h.Answer("demo", "api", v.Permission.ID, protocol.Allow, ""); err != nil {
		t.Fatal(err)
	}
	<-asked
	stateIs(t, h, "demo", "api", protocol.StateIdle)
	if err := h.Resolve("demo", protocol.User, "api"); err != nil {
		t.Fatal(err)
	}
	es, err := store.Journal("demo")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range es {
		got = append(got, e.Session+" "+e.Kind)
	}
	want := []string{"api opened", "api started", "api permission", "api decided", "api turn", "api resolved"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("journal = %v\nwant      %v", got, want)
	}
	if e := es[4]; e.Text != "Tests pass." || e.Tools != 1 || es[2].Text != "Bash: go test ./..." {
		t.Fatalf("entries = %+v", es)
	}
	for i := 1; i < len(es); i++ {
		if es[i].Seq <= es[i-1].Seq {
			t.Fatalf("seq does not rise: %+v", es)
		}
	}
}

// TestNewEntriesComeAfterTheOldOnesAfterARestart: Seq goes on from the journal
// on disk.
func TestNewEntriesComeAfterTheOldOnesAfterARestart(t *testing.T) {
	h0 := newServer(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := protocol.JournalEntry{Seq: 300, At: time.Now().UTC(), Session: firstSession, Kind: protocol.JournalTurn, Text: "Moved the store."}
	if err := store.SaveJournal("demo", []protocol.JournalEntry{old}); err != nil {
		t.Fatal(err)
	}
	h, err := New(h0.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	demo := onlyProject(t, h)
	_ = h.Send(demo, protocol.User, firstSession, "go on")
	stateIs(t, h, demo, firstSession, protocol.StateIdle)
	if es, _ := store.Journal(demo); len(es) < 2 || es[0].Seq != 300 || es[1].Seq != 301 {
		t.Fatalf("new entries must come after the old ones: %+v", es)
	}
}

// TestAPermissionDoesNotOutliveTheServer: its turn died with the server, so
// the next start closes it, once.
func TestAPermissionDoesNotOutliveTheServer(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	h.mu.Lock()
	ws := h.workspaces["demo"]
	h.note(ws, ws.sessions[firstSession], protocol.JournalEntry{Kind: protocol.JournalPermission, ID: "p1", Text: "Bash: ls"})
	h.mu.Unlock()
	for range 2 {
		h.Close()
		var err error
		if h, err = New(h.cfg); err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		closed := 0
		for _, e := range h.workspaces[onlyProject(t, h)].journal {
			if e.Kind == protocol.JournalDecided && e.ID == "p1" {
				closed++
			}
		}
		if closed != 1 || len(h.Waits()) != 0 {
			t.Fatalf("closed %d times, waits %+v", closed, h.Waits())
		}
	}
}

// TestSessionStateComesBackFromTheJournalAlone: what a session waits for
// and a failure are in the journal only, so a restart
// brings them back from it.
func TestSessionStateComesBackFromTheJournalAlone(t *testing.T) {
	f := &fake{}
	f.script = func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "break") {
			return agent.Result{ExitCode: 1, Stderr: "fake: crashed"}
		}
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	h.cfg.MaxAgentTurns = 1
	pinned(t, h, "demo")
	for _, n := range []string{"loop", "fails"} {
		_ = h.OpenSession("demo", protocol.User, n, "")
	}
	_ = h.Send("demo", firstSession, "loop", "ping")
	stateIs(t, h, "demo", "loop", protocol.StateIdle)
	_ = h.Send("demo", firstSession, "loop", "ping")
	stateIs(t, h, "demo", "loop", protocol.StateWaiting)
	_ = h.Send("demo", protocol.User, "fails", "break")
	stateIs(t, h, "demo", "fails", protocol.StateFailed)
	h.Close()

	h2, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	demo := onlyProject(t, h2)
	if v := view(t, h2, demo, "loop"); v.State != protocol.StateWaiting || v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("loop = %s %q, %d queued; want paused with 1", v.State, v.Waiting, v.Queued)
	}
	if v := view(t, h2, demo, "fails"); v.State != protocol.StateFailed {
		t.Fatalf("fails = %s, want failed", v.State)
	}
	// The pause still holds what others send, until the person writes.
	_ = h2.Send(demo, firstSession, "loop", "ping")
	if v := view(t, h2, demo, "loop"); v.State != protocol.StateWaiting || v.Queued != 2 {
		t.Fatalf("loop after another ping = %s, %d queued", v.State, v.Queued)
	}
	_ = h2.Send(demo, protocol.User, "loop", "go on")
	stateIs(t, h2, demo, "loop", protocol.StateIdle)
}

// TestAReopenedSessionDoesNotShowItsOldFailure: resolving a session closes
// what it waited for, its failure too.
func TestAReopenedSessionDoesNotShowItsOldFailure(t *testing.T) {
	f := &fake{script: func(context.Context, agent.Request) agent.Result { return agent.Result{ExitCode: 1} }}
	h := newServer(t, f)
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", protocol.User, "api", "go")
	stateIs(t, h, "demo", "api", protocol.StateFailed)
	_ = h.Resolve("demo", protocol.User, "api")
	_ = h.Reopen("demo", "api")
	if v := view(t, h, "demo", "api"); v.State != protocol.StateIdle || len(h.Waits()) != 0 {
		t.Fatalf("reopened = %s, waits %+v", v.State, h.Waits())
	}
}

// TestRotationKeepsWhatStillWaits: an old pause the person did not lift
// is not dropped with the old entries around it.
func TestRotationKeepsWhatStillWaits(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", protocol.User, "asks", "")
	old := time.Now().Add(-journalKeep - time.Hour).UTC()
	h.mu.Lock()
	ws := h.workspaces["demo"]
	h.note(ws, ws.sessions["asks"], protocol.JournalEntry{At: old, Kind: protocol.JournalPaused, Text: "stopped"})
	h.rotateJournal(ws)
	h.mu.Unlock()
	if v := view(t, h, "demo", "asks"); v.Waiting != "paused" {
		t.Fatalf("asks = %q", v.Waiting)
	}
}
