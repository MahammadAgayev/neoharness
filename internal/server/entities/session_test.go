package entities

import (
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestResolveClearsQueuedWorkButKeepsTheConversation(t *testing.T) {
	s := Session{
		Name:         "docs",
		Conversation: "original",
		Queue:        []Message{{Text: "queued"}},
		InFlight:     []Message{{Text: "running"}},
		WakeAt:       time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
		WakeNote:     "check later",
		AgentTurns:   2,
	}
	if !s.Resolve() || !s.Resolved {
		t.Fatal("the first resolve should close the session")
	}
	if s.Resolve() {
		t.Fatal("resolving again should not change the session")
	}
	if len(s.Queue) != 0 || !s.WakeAt.IsZero() || s.WakeNote != "" {
		t.Fatalf("queued work still present: queue=%v wake=%s %q", s.Queue, s.WakeAt, s.WakeNote)
	}
	if len(s.InFlight) != 1 || s.InFlight[0].Text != "running" {
		t.Fatal("the running batch belongs to the turn that is still unwinding")
	}
	if reopened, err := s.AcceptMessage("review"); err == nil || reopened || !s.Resolved {
		t.Fatalf("a peer must not reopen a resolved session: reopened=%v err=%v", reopened, err)
	}
	if reopened, err := s.AcceptMessage(protocol.User); err != nil || !reopened || s.Resolved {
		t.Fatalf("the person's message should reopen the session: reopened=%v err=%v", reopened, err)
	}
	if s.Conversation != "original" || s.AgentTurns != 0 {
		t.Fatalf("reopen must keep the conversation and reset the loop guard: conversation=%q agent turns=%d", s.Conversation, s.AgentTurns)
	}
}
