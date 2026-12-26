package opencode

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/server/agent"
)

func TestEstimateProgressUsesTheSessionAndAccountsForCostOnce(t *testing.T) {
	t.Setenv("OC_FAKE", "progress-ok")
	p := NewProvider()
	t.Cleanup(p.Close)
	a := p.Agent(agent.Settings{Command: []string{os.Args[0]}}).(*Agent)
	p.costs["ses_test"] = 1
	got, err := a.EstimateProgress(context.Background(), agent.ProgressRequest{Conversation: "ses_test", Dir: t.TempDir()})
	if err != nil || got.Percent == nil || *got.Percent != 40 || got.Left != "write the test" || got.Cost != 0.25 {
		t.Fatalf("estimate = %+v, %v", got, err)
	}
	if cost := p.turnCost("ses_test", 1.5); cost != 0.25 {
		t.Fatalf("next turn cost = %v, want 0.25", cost)
	}
}

func TestEstimateProgressFailures(t *testing.T) {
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
			got, err := a.EstimateProgress(ctx, agent.ProgressRequest{Conversation: "ses_test", Dir: t.TempDir()})
			if err == nil || got.Percent != nil {
				t.Fatalf("estimate = %+v, %v", got, err)
			}
			if mode == "progress-invalid" && got.Cost != 0.25 {
				t.Fatal("invalid model output still incurs a cost")
			}
			if mode == "progress-missing" && !errors.Is(err, agent.ErrProgressUnavailable) {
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
