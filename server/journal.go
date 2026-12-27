package server

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// The journal keeps the facts of a workspace's sessions that matter outside
// their chat, in order: the transcript is the chat, the journal what
// happened. The coordinator's board reads what came after BoardSeq. Rotation
// drops what is old, and read where there is a coordinator.

// journalKeep is how long read entries stay, and journalMax the most a
// workspace keeps, read or not, so a journal nobody reads does not grow
// without end.
const (
	journalKeep = 7 * 24 * time.Hour
	journalMax  = 2000
)

// note adds an entry to the journal of a session's workspace. Callers hold h.mu.
func (h *Server) note(ws *space, th *session, e model.JournalEntry) {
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
	h.journalSeq = max(h.journalSeq, ws.p.BoardSeq)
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
	perms   []model.JournalEntry
	failure *model.JournalEntry
	// hold says the queue waits for the person.
	hold *model.JournalEntry
}

// apply is how an entry opens and closes what waits. A permission closes
// by its decision; a failure by the next turn, a message or a dismiss; a
// hold by a message or resumed; all of it by resolved. Old journals also
// hold questions, which are gone.
func (f *facts) apply(e model.JournalEntry) {
	drop := func(es []model.JournalEntry, id string) []model.JournalEntry {
		return slices.DeleteFunc(es, func(e model.JournalEntry) bool { return e.ID == id })
	}
	switch e.Kind {
	case model.JournalPermission:
		f.perms = append(f.perms, e)
	case model.JournalDecided:
		f.perms = drop(f.perms, e.ID)
	case model.JournalFailed:
		f.failure = &e
	case model.JournalStarted:
		f.failure = nil
	case model.JournalPaused:
		f.hold = &e
	case model.JournalResumed:
		f.hold = nil
	case model.JournalWrote:
		f.failure, f.hold = nil, nil
	case model.JournalDismissed:
		// Old journals also name questions, reviews and notices, which are
		// gone.
		if e.ID == failedID {
			f.failure = nil
		}
	case model.JournalResolved:
		f.perms, f.failure, f.hold = nil, nil, nil
	}
}

// live are the entries the facts rest on, which rotation keeps however old.
func (f *facts) live() []int64 {
	var out []int64
	for _, e := range f.perms {
		out = append(out, e.Seq)
	}
	for _, e := range []*model.JournalEntry{f.failure, f.hold} {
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
		h.note(ws, th, model.JournalEntry{Kind: model.JournalDecided, ID: p.ID, Text: "lost: neoharness stopped"})
	}
	if t.Paused && f.hold == nil {
		h.note(ws, th, model.JournalEntry{Kind: model.JournalPaused})
	}
	if t.Failed != "" && !t.FailedAt.IsZero() && !t.Resolved && f.failure == nil {
		h.note(ws, th, model.JournalEntry{Kind: model.JournalFailed, Text: t.Failed, At: t.FailedAt})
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
			h.note(ws, th, model.JournalEntry{Kind: model.JournalRecap})
		}
		for _, d := range old.Done {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalDone, Text: d})
		}
		for _, a := range old.Artifacts {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalArtifact, Text: a})
		}
		if old.Reply != "" {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalTurn, Text: old.Reply, Tools: 1})
		}
		_ = workspace.SaveSession(ws.p.Name, th.t)
	}
}

// newsOf folds the entries of a session the coordinator's board has not
// shown into what it shows: plugin news, new artifacts, and the latest
// reply from a turn that ran tools without writing a summary.
func newsOf(ws *space, session string) (out prompts.News) {
	summarized, oldRecap := false, false
	var oldDone []string
	for _, e := range ws.journal {
		if e.Session != session {
			continue
		}
		if e.Kind == model.JournalStarted {
			summarized = false
		}
		if e.Kind == model.JournalRecap || e.Kind == model.JournalPlugin && e.ID == "summary" {
			summarized = true
		}
		if e.Seq <= ws.p.BoardSeq {
			continue
		}
		switch e.Kind {
		case model.JournalPlugin:
			out.Plugins = append(out.Plugins, e.Text)
		case model.JournalRecap:
			oldRecap = true
		case model.JournalDone:
			oldDone = append(oldDone, e.Text)
		case model.JournalArtifact:
			if !slices.Contains(out.Artifacts, e.Text) {
				out.Artifacts = append(out.Artifacts, e.Text)
			}
		case model.JournalTurn:
			if e.Tools > 0 && e.Text != "" && !summarized {
				out.Reply = e.Text
			}
		}
	}
	if oldRecap {
		out.Plugins = append(out.Plugins, "recap")
	}
	if len(oldDone) > 0 {
		const limit = 10
		line := "done: " + strings.Join(oldDone[:min(len(oldDone), limit)], ", ")
		if len(oldDone) > limit {
			line += fmt.Sprintf(" and %d more", len(oldDone)-limit)
		}
		out.Plugins = append(out.Plugins, line)
	}
	return out
}

// boardRead moves the coordinator's place in the journal to its end.
// Callers hold h.mu.
func (h *Server) boardRead(ws *space) {
	if len(ws.journal) == 0 || ws.p.BoardSeq >= ws.journal[len(ws.journal)-1].Seq {
		return
	}
	ws.p.BoardSeq = ws.journal[len(ws.journal)-1].Seq
	_ = workspace.Save(ws.p)
	h.rotateJournal(ws)
}

// rotateJournal drops the entries that are old and read, and writes the
// journal when it changed. Callers hold h.mu.
func (h *Server) rotateJournal(ws *space) {
	live := map[int64]bool{}
	for _, th := range ws.sessions {
		for _, seq := range th.f.live() {
			live[seq] = true
		}
	}
	// With no coordinator nobody is left to read them.
	read := int64(math.MaxInt64)
	if _, ok := ws.sessions[model.Coordinator]; ok {
		read = ws.p.BoardSeq
	}
	kept := rotateJournal(ws.journal, read, live, time.Now(), journalMax)
	if len(kept) == len(ws.journal) {
		return
	}
	ws.journal = kept
	_ = workspace.SaveJournal(ws.p.Name, kept)
}

// rotateJournal keeps an entry unless it is read, so not after readSeq, and
// older than journalKeep. At most max entries stay, the newest. A live entry
// always stays: what is open now rests on it.
func rotateJournal(entries []model.JournalEntry, readSeq int64, live map[int64]bool, now time.Time, max int) []model.JournalEntry {
	var out []model.JournalEntry
	for _, e := range entries {
		if e.Seq <= readSeq && now.Sub(e.At) > journalKeep && !live[e.Seq] {
			continue
		}
		out = append(out, e)
	}
	for over := len(out) - max; over > 0; {
		i := slices.IndexFunc(out, func(e model.JournalEntry) bool { return !live[e.Seq] })
		if i < 0 {
			break
		}
		out = slices.Delete(out, i, i+1)
		over--
	}
	return out
}
