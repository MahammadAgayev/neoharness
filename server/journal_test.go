package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// TestNewsLeftOnASessionMovesToTheJournal: news a session kept from before the
// journal still reaches the coordinator.
func TestNewsLeftOnASessionMovesToTheJournal(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &workspace.Session{Name: "old", Role: model.RoleSession, News: &workspace.News{Recap: true, Done: []string{"Add the route"}}}
	if err := workspace.SaveSession("demo", old); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	_ = h.Send("demo", model.User, model.Coordinator, "status?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	rs := f.requests()
	if p := rs[len(rs)-1].Prompt; !strings.Contains(p, "New: recap; done: Add the route.") {
		t.Fatalf("board = %q", p)
	}
	ts, _ := workspace.Sessions("demo")
	for _, t2 := range ts {
		if t2.News != nil {
			t.Fatalf("%s still keeps its news on the session", t2.Name)
		}
	}
}

// TestRotateJournalDropsWhatIsReadAndOld: an entry goes when it is read and
// older than journalKeep, unless what is open rests on it; and the journal
// never holds more than journalMax.
func TestRotateJournalDropsWhatIsReadAndOld(t *testing.T) {
	now := time.Now()
	old := now.Add(-journalKeep - time.Hour)
	items := []model.JournalEntry{
		{Seq: 1, At: old, Kind: model.JournalRecap},    // read and old: goes
		{Seq: 9, At: old, Kind: model.JournalRecap},    // the board has not passed it: stays
		{Seq: 4, At: now, Kind: model.JournalArtifact}, // too new: stays
		{Seq: 5, At: old, Kind: model.JournalFailed},   // still open: stays
	}
	live := map[int64]bool{5: true}
	var seqs []int64
	for _, it := range rotateJournal(items, 5, live, now, 10) {
		seqs = append(seqs, it.Seq)
	}
	if !slices.Equal(seqs, []int64{9, 4, 5}) {
		t.Fatalf("kept %v", seqs)
	}
	got := rotateJournal(items, 0, live, now, 2)
	if len(got) != 2 || got[0].Seq != 4 || got[1].Seq != 5 {
		t.Fatalf("the cap keeps the newest and the live: %+v", got)
	}
}

// With no coordinator nobody reads the journal, so what is old goes.
func TestTheJournalIsTrimmedWithNoCoordinator(t *testing.T) {
	h := newHub(t, &fake{})
	name := openFolder(t, h, t.TempDir())
	h.mu.Lock()
	defer h.mu.Unlock()
	ws := h.workspaces[name]
	h.note(ws, ws.sessions[firstSession], model.JournalEntry{At: time.Now().Add(-journalKeep - time.Hour), Kind: model.JournalRecap})
	h.rotateJournal(ws)
	if len(ws.journal) != 0 {
		t.Fatalf("journal = %+v", ws.journal)
	}
}

// TestTheJournalKeepsWhatHappens: what happens to a session that matters
// outside its chat is in its workspace's journal, in order.
func TestTheJournalKeepsWhatHappens(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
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
	if err := h.OpenSession("demo", model.Coordinator, "api", "run tests"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "api", model.StateWaiting)
	if live := workspaceView(t, h, "demo").Live; live != 1 {
		t.Fatalf("live = %d; the turn that waits for a permission runs", live)
	}
	v := view(t, h, "demo", "api")
	if err := h.Answer("demo", "api", v.Permission.ID, model.Allow, ""); err != nil {
		t.Fatal(err)
	}
	<-asked
	stateIs(t, h, "demo", "api", model.StateIdle)
	if err := h.Resolve("demo", model.User, "api"); err != nil {
		t.Fatal(err)
	}
	es, err := workspace.Journal("demo")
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
// into the journal once, and its board still shows what was not read.
func TestTheNewsLogBecomesTheJournal(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	if _, err := h0.addSession(h0.workspaces["demo"], "run", model.RoleSession, model.Location{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	h0.Close()
	old := `{"seq":3,"at":"` + time.Now().UTC().Format(time.RFC3339) + `","session":"run","kind":"reply","text":"Moved the store."}` + "\n"
	if err := os.WriteFile(filepath.Join(workspace.Dir("demo"), "news.jsonl"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := os.Stat(filepath.Join(workspace.Dir("demo"), "news.jsonl")); !os.IsNotExist(err) {
		t.Fatal("the news log is still there")
	}
	_ = h.Send("demo", model.User, model.Coordinator, "status?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	rs := f.requests()
	if p := rs[len(rs)-1].Prompt; !strings.Contains(p, "- run: idle.\n  New: reply: Moved the store.") {
		t.Fatalf("board = %q", p)
	}
	_ = h.Send("demo", model.User, model.Coordinator, "and now?")
	stateIs(t, h, "demo", model.Coordinator, model.StateIdle)
	if es, _ := workspace.Journal("demo"); es[0].Seq != 3 || es[len(es)-1].Seq <= 3 {
		t.Fatalf("new entries must come after the old ones: %+v", es)
	}
}

// TestWhatSessionsKeptBeforeTheJournalStillWaits: a question and a
// failure a session kept from before the journal still wait after the
// upgrade, once, and a permission does not outlive the server.
func TestWhatSessionsKeptBeforeTheJournalStillWaits(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	ws := h0.workspaces["demo"]
	for _, n := range []string{"asks", "done"} {
		if _, err := h0.addSession(ws, n, model.RoleSession, model.Location{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	h0.note(ws, ws.sessions["done"], model.JournalEntry{Kind: model.JournalPermission, ID: "p1", Text: "Bash: ls"})
	h0.Close()
	at := time.Now().Add(-time.Hour).UTC()
	edit := func(name string, f func(*workspace.Session)) {
		ts, _ := workspace.Sessions("demo")
		for _, th := range ts {
			if th.Name == name {
				f(th)
				_ = workspace.SaveSession("demo", th)
			}
		}
	}
	edit("asks", func(th *workspace.Session) { th.Asking, th.AskedAt = "which branch?", at })
	edit("done", func(th *workspace.Session) { th.Failed, th.FailedAt = "crashed", at.Add(time.Second) })

	open := func() (*Server, []string) {
		h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return &fake{} }})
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
	if !slices.ContainsFunc(es, func(e model.JournalEntry) bool { return e.Kind == model.JournalDecided && e.ID == "p1" }) {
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
	h := newHub(t, f)
	h.cfg.MaxAgentTurns = 1
	pinned(t, h, "demo")
	for _, n := range []string{"asks", "loop", "fails"} {
		_ = h.OpenSession("demo", model.User, n, "")
	}
	h.mu.Lock()
	ws := h.workspaces["demo"]
	h.note(ws, ws.sessions["asks"], model.JournalEntry{Kind: model.JournalAsked, ID: "q1", Text: "which branch?"})
	h.mu.Unlock()
	_ = h.Send("demo", model.Coordinator, "loop", "ping")
	stateIs(t, h, "demo", "loop", model.StateIdle)
	_ = h.Send("demo", model.Coordinator, "loop", "ping")
	stateIs(t, h, "demo", "loop", model.StateWaiting)
	_ = h.Send("demo", model.User, "fails", "break")
	stateIs(t, h, "demo", "fails", model.StateFailed)
	h.Close()

	ts, _ := workspace.Sessions("demo")
	for _, th := range ts {
		if th.Asking != "" || th.Paused || th.Failed != "" {
			t.Fatalf("%s keeps state outside the journal: %+v", th.Name, th)
		}
	}
	h2, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if v := view(t, h2, "demo", "asks"); v.State != model.StateIdle || v.Waiting != "" {
		t.Fatalf("asks = %s %q, want idle: an old question waits for nobody", v.State, v.Waiting)
	}
	if slices.ContainsFunc(h2.Waits(), func(w model.Wait) bool { return w.Session == "asks" }) {
		t.Fatalf("waits = %+v, want none for asks", h2.Waits())
	}
	if v := view(t, h2, "demo", "loop"); v.State != model.StateWaiting || v.Waiting != "paused" || v.Queued != 1 {
		t.Fatalf("loop = %s %q, %d queued; want paused with 1", v.State, v.Waiting, v.Queued)
	}
	if v := view(t, h2, "demo", "fails"); v.State != model.StateFailed {
		t.Fatalf("fails = %s, want failed", v.State)
	}
	// The pause still holds what others send, until the person writes.
	_ = h2.Send("demo", model.Coordinator, "loop", "ping")
	if v := view(t, h2, "demo", "loop"); v.State != model.StateWaiting || v.Queued != 2 {
		t.Fatalf("loop after another ping = %s, %d queued", v.State, v.Queued)
	}
	_ = h2.Send("demo", model.User, "loop", "go on")
	stateIs(t, h2, "demo", "loop", model.StateIdle)
}

// TestAReopenedSessionDoesNotShowItsOldFailure: resolving a session closes
// what it waited for, its failure too.
func TestAReopenedSessionDoesNotShowItsOldFailure(t *testing.T) {
	f := &fake{script: func(context.Context, agent.Request) agent.Result { return agent.Result{ExitCode: 1} }}
	h := newHub(t, f)
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", model.User, "api", "go")
	stateIs(t, h, "demo", "api", model.StateFailed)
	_ = h.Resolve("demo", model.User, "api")
	_ = h.Reopen("demo", "api")
	if v := view(t, h, "demo", "api"); v.State != model.StateIdle || len(h.Waits()) != 0 {
		t.Fatalf("reopened = %s, waits %+v", v.State, h.Waits())
	}
}

// TestRotationKeepsWhatStillWaits: an old pause the person did not lift
// is not dropped with the read entries around it.
func TestRotationKeepsWhatStillWaits(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	_ = h.OpenSession("demo", model.User, "asks", "")
	old := time.Now().Add(-journalKeep - time.Hour).UTC()
	h.mu.Lock()
	ws := h.workspaces["demo"]
	h.note(ws, ws.sessions["asks"], model.JournalEntry{At: old, Kind: model.JournalPaused, Text: "stopped"})
	h.mu.Unlock()
	h.mu.Lock()
	h.boardRead(ws)
	h.rotateJournal(ws)
	h.mu.Unlock()
	if v := view(t, h, "demo", "asks"); v.Waiting != "paused" {
		t.Fatalf("asks = %q", v.Waiting)
	}
}

// TestOldNewsOfAFailureThatIsOverDoesNotWait: a session's old news said its
// turn failed, but a later turn ended well; the failure does not come back.
func TestOldNewsOfAFailureThatIsOverDoesNotWait(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &workspace.Session{Name: "old", Role: model.RoleSession, Reply: "Done.", News: &workspace.News{Reply: "Done.", Failed: true}}
	if err := workspace.SaveSession("demo", old); err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return &fake{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if ws := h.Waits(); slices.ContainsFunc(ws, func(w model.Wait) bool { return w.Kind == model.WaitFailed }) {
		t.Fatalf("waits = %+v", ws)
	}
}
