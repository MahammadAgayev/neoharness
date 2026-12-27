package opencode

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

func TestAskUsesTheSessionAndAccountsForCostOnce(t *testing.T) {
	t.Setenv("OC_FAKE", "progress-ok")
	p := NewProvider()
	t.Cleanup(p.Close)
	a := p.Agent(agent.Settings{Command: []string{os.Args[0]}}).(*Agent)
	p.costs["ses_test"] = 1
	got, err := a.Ask(context.Background(), agent.AskRequest{Conversation: "ses_test", Dir: t.TempDir(), Prompt: "Give an answer."})
	if err != nil || string(got.JSON) != `{"percent":40,"left":"write the test"}` || got.Cost != 0.25 {
		t.Fatalf("estimate = %+v, %v", got, err)
	}
	if cost := p.turnCost("ses_test", 1.5); cost != 0.25 {
		t.Fatalf("next turn cost = %v, want 0.25", cost)
	}
}

func TestAskFailures(t *testing.T) {
	for _, mode := range []string{"progress-invalid", "progress-missing", "progress-cancel"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("OC_FAKE", mode)
			p := NewProvider()
			t.Cleanup(p.Close)
			a := p.Agent(agent.Settings{Command: []string{os.Args[0]}}).(*Agent)
			ctx := context.Background()
			if mode == "progress-cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			got, err := a.Ask(ctx, agent.AskRequest{Conversation: "ses_test", Dir: t.TempDir(), Prompt: "Give an answer."})
			if mode == "progress-invalid" {
				if err != nil || string(got.JSON) != "not an estimate" || got.Cost != 0.25 {
					t.Fatalf("invalid model output and cost = %+v, %v", got, err)
				}
				return
			}
			if err == nil || got.JSON != nil {
				t.Fatalf("estimate = %+v, %v", got, err)
			}
			if mode == "progress-missing" && !errors.Is(err, agent.ErrAskUnavailable) {
				t.Fatal(err)
			}
			if mode == "progress-cancel" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
}

func TestTurnCostRefreshesASnapshotThatOverlappedProgress(t *testing.T) {
	t.Setenv("OC_FAKE", "progress-total")
	p := NewProvider()
	t.Cleanup(p.Close)
	a := p.Agent(agent.Settings{Command: []string{os.Args[0]}}).(*Agent)
	p.costs["ses_test"] = 1.25
	request := agent.Request{Cwd: t.TempDir()}
	settled := make(chan struct{})
	close(settled)
	total := a.settledCost(context.Background(), request, "ses_test", settled, 1.25)
	if cost := p.turnCost("ses_test", total); cost != 0.25 {
		t.Fatalf("overlapping turn cost = %v, want 0.25", cost)
	}
}
