package hub

import (
	"maps"
	"math"
	"slices"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/hub/prompts"
	"github.com/MahammadAgayev/neoharness/hub/workspace"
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
func (h *Hub) note(ws *space, th *thread, e model.JournalEntry) {
	if th.deleted {
		return
	}
	h.journalSeq++
	e.Seq, e.Thread = h.journalSeq, th.t.Name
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
// it, and makes it agree with what the threads kept. Callers hold h.mu.
func (h *Hub) loadJournal(ws *space) {
	ws.journal, _ = workspace.Journal(ws.p.Name)
	h.journalSeq = max(h.journalSeq, ws.p.BoardSeq)
	h.migrate(ws)
	h.fold(ws)
	for _, n := range slices.Sorted(maps.Keys(ws.threads)) {
		h.reconcile(ws, ws.threads[n])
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
	ask     *model.JournalEntry
	failure *model.JournalEntry
	// hold says the queue waits for the person, with or without a question.
	hold *model.JournalEntry
}

// apply is how an entry opens and closes what waits. A permission closes
// by its decision; a question by a message of the person or a skip; a
// failure by the next turn, a message or a dismiss; a hold by a
// message or resumed; all of it by resolved.
func (f *facts) apply(e model.JournalEntry) {
	drop := func(es []model.JournalEntry, id string) []model.JournalEntry {
		return slices.DeleteFunc(es, func(e model.JournalEntry) bool { return e.ID == id })
	}
	switch e.Kind {
	case model.JournalPermission:
		f.perms = append(f.perms, e)
	case model.JournalDecided:
		f.perms = drop(f.perms, e.ID)
	case model.JournalAsked:
		f.ask = &e
	case model.JournalFailed:
		f.failure = &e
	case model.JournalStarted:
		f.failure = nil
	case model.JournalPaused:
		f.hold = &e
	case model.JournalResumed:
		f.hold = nil
	case model.JournalWrote:
		f.ask, f.failure, f.hold = nil, nil, nil
	case model.JournalDismissed:
		// No ID is a skipped question. Old journals also name reviews and
		// notices, which are gone.
		if e.ID == failedID {
			f.failure = nil
		} else if e.ID == "" {
			f.ask = nil
		}
	case model.JournalResolved:
		f.perms, f.ask, f.failure, f.hold = nil, nil, nil, nil
	}
}

// live are the entries the facts rest on, which rotation keeps however old.
func (f *facts) live() []int64 {
	var out []int64
	for _, e := range f.perms {
		out = append(out, e.Seq)
	}
	for _, e := range []*model.JournalEntry{f.ask, f.failure, f.hold} {
		if e != nil {
			out = append(out, e.Seq)
		}
	}
	return out
}

// fold builds every session's facts from the journal. Callers hold h.mu.
func (h *Hub) fold(ws *space) {
	for _, th := range ws.threads {
		th.f = facts{}
	}
	for _, e := range ws.journal {
		if th, ok := ws.threads[e.Thread]; ok {
			th.f.apply(e)
		}
	}
}

// reconcile makes a thread's journal agree with the world at start, and
// moves into it what the thread kept in its own file before the journal.
// A permission never outlives the hub, as its turn died with it. Callers
// hold h.mu.
func (h *Hub) reconcile(ws *space, th *thread) {
	t, f := th.t, &th.f
	for _, p := range slices.Clone(f.perms) {
		h.note(ws, th, model.JournalEntry{Kind: model.JournalDecided, ID: p.ID, Text: "lost: neoharness stopped"})
	}
	if t.Asking != "" && f.ask == nil {
		h.note(ws, th, model.JournalEntry{Kind: model.JournalAsked, Text: t.Asking, At: t.AskedAt})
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
		_ = workspace.SaveThread(ws.p.Name, t)
	}
}

// migrate moves what came before the journal into it, once: the news log,
// and the news each thread kept in its thread.json. A failure in that news
// may be over; reconcile moves in the one that still stands. Callers hold
// h.mu.
func (h *Hub) migrate(ws *space) {
	if old, _ := workspace.OldNews(ws.p.Name); len(old) > 0 {
		ws.journal = append(old, ws.journal...)
		_ = workspace.SaveJournal(ws.p.Name, ws.journal)
	}
	if len(ws.journal) > 0 {
		h.journalSeq = max(h.journalSeq, ws.journal[len(ws.journal)-1].Seq)
	}
	for _, n := range slices.Sorted(maps.Keys(ws.threads)) {
		th := ws.threads[n]
		old := th.t.News
		if old == nil {
			continue
		}
		th.t.News = nil
		if old.Recap {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalRecap, Text: th.t.Recap})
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
		_ = workspace.SaveThread(ws.p.Name, th.t)
	}
}

// newsOf folds the entries of a session the coordinator's board has not
// shown into what it shows: a recap, todo items done, artifacts named
// once, and the reply of a turn that ran tools and brought no recap, the
// newest. A failure shows as the thread's state, not here.
func newsOf(ws *space, thread string) (out prompts.News) {
	recapped := false
	for _, e := range ws.journal {
		if e.Thread != thread {
			continue
		}
		if e.Kind == model.JournalStarted {
			recapped = false
		}
		if e.Kind == model.JournalRecap {
			recapped = true
		}
		if e.Seq <= ws.p.BoardSeq {
			continue
		}
		switch e.Kind {
		case model.JournalRecap:
			out.Recap = true
		case model.JournalDone:
			out.Done = append(out.Done, e.Text)
		case model.JournalArtifact:
			if !slices.Contains(out.Artifacts, e.Text) {
				out.Artifacts = append(out.Artifacts, e.Text)
			}
		case model.JournalTurn:
			if e.Tools > 0 && e.Text != "" && !recapped {
				out.Reply = e.Text
			}
		}
	}
	return out
}

// boardRead moves the coordinator's place in the journal to its end.
// Callers hold h.mu.
func (h *Hub) boardRead(ws *space) {
	if len(ws.journal) == 0 || ws.p.BoardSeq >= ws.journal[len(ws.journal)-1].Seq {
		return
	}
	ws.p.BoardSeq = ws.journal[len(ws.journal)-1].Seq
	_ = workspace.Save(ws.p)
	h.rotateJournal(ws)
}

// rotateJournal drops the entries that are old and read, and writes the
// journal when it changed. Callers hold h.mu.
func (h *Hub) rotateJournal(ws *space) {
	live := map[int64]bool{}
	for _, th := range ws.threads {
		for _, seq := range th.f.live() {
			live[seq] = true
		}
	}
	// With no coordinator nobody is left to read them.
	read := int64(math.MaxInt64)
	if _, ok := ws.threads[model.Coordinator]; ok {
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
