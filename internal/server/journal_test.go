package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
)

// TestNewsLeftOnASessionMovesToTheJournal: news a session kept from before the
// journal is still told.
func TestNewsLeftOnASessionMovesToTheJournal(t *testing.T) {
	h0 := newServer(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &entities.Session{Name: "old", News: &entities.News{Recap: true, Done: []string{"Add the route"}}}
	if err := store.SaveSession("demo", old); err != nil {
		t.Fatal(err)
	}
	h, err := New(h0.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	es, _ := h.Journal("demo", 100)
	if len(es) != 2 || es[0].Kind != protocol.JournalRecap || es[1].Kind != protocol.JournalDone || es[1].Text != "Add the route" {
		t.Fatalf("journal = %+v", es)
	}
	ts, _ := store.Sessions("demo")
	for _, t2 := range ts {
		if t2.News != nil {
			t.Fatalf("%s still keeps its news on the session", t2.Name)
		}
	}
}

// TestRotateJournalDropsWhatIsOld: an entry goes when it is older than
// journalKeep, unless what is open rests on it; and the journal
// never holds more than journalMax.
func TestRotateJournalDropsWhatIsOld(t *testing.T) {
	now := time.Now()
	old := now.Add(-journalKeep - time.Hour)
	items := []protocol.JournalEntry{
		{Seq: 1, At: old, Kind: protocol.JournalRecap},    // old: goes
		{Seq: 4, At: now, Kind: protocol.JournalArtifact}, // too new: stays
		{Seq: 5, At: old, Kind: protocol.JournalFailed},   // still open: stays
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

// TestTheNewsLogBecomesTheJournal: a server that kept a news log moves it
// into the journal once, and new entries come after it.
func TestTheNewsLogBecomesTheJournal(t *testing.T) {
	h0 := newServer(t, &fake{})
	pinned(t, h0, "demo")
	if _, err := h0.addSession(h0.workspaces["demo"], "run", protocol.Location{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	h0.Close()
	old := `{"seq":3,"at":"` + time.Now().UTC().Format(time.RFC3339) + `","session":"run","kind":"reply","text":"Moved the store."}` + "\n"
	if err := os.WriteFile(filepath.Join(store.Dir("demo"), "news.jsonl"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := New(h0.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := os.Stat(filepath.Join(store.Dir("demo"), "news.jsonl")); !os.IsNotExist(err) {
		t.Fatal("the news log is still there")
	}
	_ = h.Send("demo", protocol.User, firstSession, "go on")
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
	if es, _ := store.Journal("demo"); es[0].Seq != 3 || es[0].Text != "Moved the store." || es[len(es)-1].Seq <= 3 {
		t.Fatalf("new entries must come after the old ones: %+v", es)
	}
}

// TestWhatSessionsKeptBeforeTheJournalStillWaits: a question and a
// failure a session kept from before the journal still wait after the
// upgrade, once, and a permission does not outlive the server.
func TestWhatSessionsKeptBeforeTheJournalStillWaits(t *testing.T) {
	h0 := newServer(t, &fake{})
	pinned(t, h0, "demo")
	ws := h0.workspaces["demo"]
	for _, n := range []string{"asks", "done"} {
		if _, err := h0.addSession(ws, n, protocol.Location{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	h0.note(ws, ws.sessions["done"], protocol.JournalEntry{Kind: protocol.JournalPermission, ID: "p1", Text: "Bash: ls"})
	h0.Close()
	at := time.Now().Add(-time.Hour).UTC()
	edit := func(name string, f func(*entities.Session)) {
		ts, _ := store.Sessions("demo")
		for _, th := range ts {
			if th.Name == name {
				f(th)
				_ = store.SaveSession("demo", th)
			}
		}
	}
	edit("asks", func(th *entities.Session) { th.Asking, th.AskedAt = "which branch?", at })
	edit("done", func(th *entities.Session) { th.Failed, th.FailedAt = "crashed", at.Add(time.Second) })

	open := func() (*Server, []string) {
		h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return &fake{} }})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range h.Waits() {
			got = append(got, w.Session+" "+string(w.Kind)+" "+w.Text)
		}
		return h, got
	}
	h, got := open()
	// A question kept before the journal waits for nobody: questions are gone.
	want := "done failed crashed"
	if strings.Join(got, ", ") != want {
		t.Fatalf("waits = %v\nwant    %s", got, want)
	}
	n := len(h.workspaces["demo"].journal)
	h.Close()
	h, got = open()
	defer h.Close()
	if strings.Join(got, ", ") != want || len(h.workspaces["demo"].journal) != n {
		t.Fatalf("a second start changed the journal: %v, %d entries, then %d", got, n, len(h.workspaces["demo"].journal))
	}
	es := h.workspaces["demo"].journal
	if !slices.ContainsFunc(es, func(e protocol.JournalEntry) bool { return e.Kind == protocol.JournalDecided && e.ID == "p1" }) {
		t.Fatalf("the permission is still open: %+v", es)
	}
}

// TestSessionStateComesBackFromTheJournalAlone: what a session waits for
// and a failure are in the journal only, so a restart
// brings them back from it, and the session's own file keeps none of them.
// A question from an old journal waits for nobody: questions are gone.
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
	for _, n := range []string{"asks", "loop", "fails"} {
		_ = h.OpenSession("demo", protocol.User, n, "")
	}
	h.mu.Lock()
	ws := h.workspaces["demo"]
	h.note(ws, ws.sessions["asks"], protocol.JournalEntry{Kind: protocol.JournalAsked, ID: "q1", Text: "which branch?"})
	h.mu.Unlock()
	_ = h.Send("demo", firstSession, "loop", "ping")
	stateIs(t, h, "demo", "loop", protocol.StateIdle)
	_ = h.Send("demo", firstSession, "loop", "ping")
	stateIs(t, h, "demo", "loop", protocol.StateWaiting)
	_ = h.Send("demo", protocol.User, "fails", "break")
	stateIs(t, h, "demo", "fails", protocol.StateFailed)
	h.Close()

	ts, _ := store.Sessions("demo")
	for _, th := range ts {
		if th.Asking != "" || th.Paused || th.Failed != "" {
			t.Fatalf("%s keeps state outside the journal: %+v", th.Name, th)
		}
	}
	h2, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if v := view(t, h2, "demo", "asks"); v.State != protocol.StateIdle || v.Waiting != "" {
		t.Fatalf("asks = %s %q, want idle: an old question waits for nobody", v.State, v.Waiting)
	}
	if slices.ContainsFunc(h2.Waits(), func(w protocol.Wait) bool { return w.Session == "asks" }) {
		t.Fatalf("waits = %+v, want none for asks", h2.Waits())
	}
	if v := view(t, h2, "demo", "loop"); v.State != protocol.StateWaiting || v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("loop = %s %q, %d queued; want paused with 1", v.State, v.Waiting, v.Queued)
	}
	if v := view(t, h2, "demo", "fails"); v.State != protocol.StateFailed {
		t.Fatalf("fails = %s, want failed", v.State)
	}
	// The pause still holds what others send, until the person writes.
	_ = h2.Send("demo", firstSession, "loop", "ping")
	if v := view(t, h2, "demo", "loop"); v.State != protocol.StateWaiting || v.Queued != 2 {
		t.Fatalf("loop after another ping = %s, %d queued", v.State, v.Queued)
	}
	_ = h2.Send("demo", protocol.User, "loop", "go on")
	stateIs(t, h2, "demo", "loop", protocol.StateIdle)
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

// TestOldNewsOfAFailureThatIsOverDoesNotWait: a session's old news said its
// turn failed, but a later turn ended well; the failure does not come back.
func TestOldNewsOfAFailureThatIsOverDoesNotWait(t *testing.T) {
	h0 := newServer(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &entities.Session{Name: "old", Reply: "Done.", News: &entities.News{Reply: "Done.", Failed: true}}
	if err := store.SaveSession("demo", old); err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Factory: func(string, entities.Workspace, entities.Session) agent.Agent { return &fake{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if ws := h.Waits(); slices.ContainsFunc(ws, func(w protocol.Wait) bool { return w.Kind == protocol.WaitFailed }) {
		t.Fatalf("waits = %+v", ws)
	}
}
