package server

import (
	"maps"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/workspace"
)

// The journal keeps the facts of a workspace's sessions that matter outside
// their chat, in order: the transcript is the chat, the journal what
// happened. Rotation drops what is old.

// journalKeep is how long entries stay, and journalMax the most a workspace
// keeps.
const (
	journalKeep = 7 * 24 * time.Hour
	journalMax  = 2000
)

// note adds an entry to the journal of a session's workspace. Callers hold h.mu.
func (h *Server) note(ws *space, th *session, e protocol.JournalEntry) {
	if th.deleted {
		return
	}
	h.journalSeq++
	e.Seq, e.Session = h.journalSeq, th.t.Name
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	ws.journal = append(ws.journal, e)
	th.f.apply(e)
	_ = workspace.AppendJournal(ws.p.Name, e)
	if len(ws.journal) > journalMax+journalMax/10 {
		h.rotateJournal(ws)
	}
}

// loadJournal reads a workspace's journal, moves into it what came before
// it, and makes it agree with what the sessions kept. Callers hold h.mu.
func (h *Server) loadJournal(ws *space) {
	ws.journal, _ = workspace.Journal(ws.p.Name)
	h.migrate(ws)
	h.fold(ws)
	for _, n := range slices.Sorted(maps.Keys(ws.sessions)) {
		h.reconcile(ws, ws.sessions[n])
	}
	h.rotateJournal(ws)
}

// facts is what a session's journal says of it now: what waits on the
// person, and why its queue holds. It is a
// cache of the journal: fold builds it at load and note keeps it, both
// through apply, so the turn rules read it without a scan and it cannot
// say other than the journal.
type facts struct {
	perms   []protocol.JournalEntry
	failure *protocol.JournalEntry
	// hold says the queue waits for the person.
	hold *protocol.JournalEntry
}

// apply is how an entry opens and closes what waits. A permission closes
// by its decision; a failure by the next turn, a message or a dismiss; a
// hold by a message or resumed; all of it by resolved. Old journals also
// hold questions, which are gone.
func (f *facts) apply(e protocol.JournalEntry) {
	drop := func(es []protocol.JournalEntry, id string) []protocol.JournalEntry {
		return slices.DeleteFunc(es, func(e protocol.JournalEntry) bool { return e.ID == id })
	}
	switch e.Kind {
	case protocol.JournalPermission:
		f.perms = append(f.perms, e)
	case protocol.JournalDecided:
		f.perms = drop(f.perms, e.ID)
	case protocol.JournalFailed:
		f.failure = &e
	case protocol.JournalStarted:
		f.failure = nil
	case protocol.JournalPaused:
		f.hold = &e
	case protocol.JournalResumed:
		f.hold = nil
	case protocol.JournalWrote:
		f.failure, f.hold = nil, nil
	case protocol.JournalDismissed:
		// Old journals also name questions, reviews and notices, which are
		// gone.
		if e.ID == failedID {
			f.failure = nil
		}
	case protocol.JournalResolved:
		f.perms, f.failure, f.hold = nil, nil, nil
	}
}

// live are the entries the facts rest on, which rotation keeps however old.
func (f *facts) live() []int64 {
	var out []int64
	for _, e := range f.perms {
		out = append(out, e.Seq)
	}
	for _, e := range []*protocol.JournalEntry{f.failure, f.hold} {
		if e != nil {
			out = append(out, e.Seq)
		}
	}
	return out
}

// fold builds every session's facts from the journal. Callers hold h.mu.
func (h *Server) fold(ws *space) {
	for _, th := range ws.sessions {
		th.f = facts{}
	}
	for _, e := range ws.journal {
		if th, ok := ws.sessions[e.Session]; ok {
			th.f.apply(e)
		}
	}
}

// reconcile makes a session's journal agree with the world at start, and
// moves into it what the session kept in its own file before the journal.
// A permission never outlives the server, as its turn died with it. Callers
// hold h.mu.
func (h *Server) reconcile(ws *space, th *session) {
	t, f := th.t, &th.f
	for _, p := range slices.Clone(f.perms) {
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalDecided, ID: p.ID, Text: "lost: neoharness stopped"})
	}
	if t.Paused && f.hold == nil {
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalPaused})
	}
	if t.Failed != "" && !t.FailedAt.IsZero() && !t.Resolved && f.failure == nil {
		h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalFailed, Text: t.Failed, At: t.FailedAt})
	}
	if t.Asking != "" || t.Paused || t.Failed != "" || !t.FailedAt.IsZero() {
		t.Asking, t.AskedAt, t.Paused = "", time.Time{}, false
		t.Failed, t.FailedAt = "", time.Time{}
		_ = workspace.SaveSession(ws.p.Name, t)
	}
}

// migrate moves what came before the journal into it, once: the news log,
// and the news each session kept in its session.json. A failure in that news
// may be over; reconcile moves in the one that still stands. Callers hold
// h.mu.
func (h *Server) migrate(ws *space) {
	if old, _ := workspace.OldNews(ws.p.Name); len(old) > 0 {
		ws.journal = append(old, ws.journal...)
		_ = workspace.SaveJournal(ws.p.Name, ws.journal)
	}
	if len(ws.journal) > 0 {
		h.journalSeq = max(h.journalSeq, ws.journal[len(ws.journal)-1].Seq)
	}
	for _, n := range slices.Sorted(maps.Keys(ws.sessions)) {
		th := ws.sessions[n]
		old := th.t.News
		if old == nil {
			continue
		}
		th.t.News = nil
		if old.Recap {
			h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalRecap})
		}
		for _, d := range old.Done {
			h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalDone, Text: d})
		}
		for _, a := range old.Artifacts {
			h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalArtifact, Text: a})
		}
		if old.Reply != "" {
			h.note(ws, th, protocol.JournalEntry{Kind: protocol.JournalTurn, Text: old.Reply, Tools: 1})
		}
		_ = workspace.SaveSession(ws.p.Name, th.t)
	}
}

// Journal is the last n entries of a workspace's journal, oldest first.
func (h *Server) Journal(workspaceName string, n int) ([]protocol.JournalEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return nil, err
	}
	return slices.Clone(ws.journal[max(len(ws.journal)-n, 0):]), nil
}

// rotateJournal drops the old entries, and writes the journal when it
// changed. Callers hold h.mu.
func (h *Server) rotateJournal(ws *space) {
	live := map[int64]bool{}
	for _, th := range ws.sessions {
		for _, seq := range th.f.live() {
			live[seq] = true
		}
	}
	kept := rotateJournal(ws.journal, live, time.Now(), journalMax)
	if len(kept) == len(ws.journal) {
		return
	}
	ws.journal = kept
	_ = workspace.SaveJournal(ws.p.Name, kept)
}

// rotateJournal keeps an entry unless it is older than journalKeep. At most max entries stay, the newest. A live entry
// always stays: what is open now rests on it.
func rotateJournal(entries []protocol.JournalEntry, live map[int64]bool, now time.Time, max int) []protocol.JournalEntry {
	var out []protocol.JournalEntry
	for _, e := range entries {
		if now.Sub(e.At) > journalKeep && !live[e.Seq] {
			continue
		}
		out = append(out, e)
	}
	for over := len(out) - max; over > 0; {
		i := slices.IndexFunc(out, func(e protocol.JournalEntry) bool { return !live[e.Seq] })
		if i < 0 {
			break
		}
		out = slices.Delete(out, i, i+1)
		over--
	}
	return out
}
