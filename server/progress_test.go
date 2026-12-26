package server

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

type progressAgent struct {
	*fake
	estimate func(context.Context) (agent.ProgressEstimate, error)
}

func (f progressAgent) EstimateProgress(ctx context.Context, req agent.ProgressRequest) (agent.ProgressEstimate, error) {
	return f.estimate(ctx)
}

func progressHub(t *testing.T, f progressAgent, setting string) *Server {
	t.Helper()
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }, NoTodos: true, Progress: setting})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	return h
}

func TestShortTurnDoesNotAskForProgress(t *testing.T) {
	asked := make(chan struct{}, 1)
	f := progressAgent{
		fake: &fake{script: func(context.Context, agent.Request) agent.Result {
			return agent.Result{Tools: 1}
		}},
		estimate: func(context.Context) (agent.ProgressEstimate, error) {
			asked <- struct{}{}
			return agent.ProgressEstimate{}, nil
		},
	}
	h := progressHub(t, f, "")
	if err := h.OpenSession("demo", model.User, "main", "short work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "main", model.StateIdle)
	h.wg.Wait()
	if len(asked) != 0 {
		t.Fatal("a short turn asked for progress")
	}
}

func TestProgressDuringWorkStaysOutOfTheTranscript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		stopped := make(chan error, 1)
		var calls atomic.Int32
		f := progressAgent{
			fake: &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
				active, stop := context.WithCancel(ctx)
				defer stop()
				req.WatchProgress(active, "ses_first", "model-a")
				select {
				case <-finish:
				case <-ctx.Done():
				}
				return agent.Result{Tools: 1, Model: "model-a", Conversation: "ses_first"}
			}},
			estimate: func(ctx context.Context) (agent.ProgressEstimate, error) {
				if calls.Add(1) == 1 {
					return agent.ProgressEstimate{Percent: new(40), Left: "write the test", Cost: 0.25}, nil
				}
				<-ctx.Done()
				stopped <- ctx.Err()
				return agent.ProgressEstimate{Percent: new(80), Left: "late answer"}, nil
			},
		}
		h := progressHub(t, f, "")
		if err := h.OpenSession("demo", model.User, "main", "do the work"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		before, _ := h.Events("demo", "main", 0)
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if calls.Load() != 0 {
			t.Fatal("asked for progress before 30 seconds")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		v := view(t, h, "demo", "main")
		if v.Progress == nil || v.Progress.Percent != 40 || v.Progress.Stale || v.State != model.StateRunning || len(v.Todos) != 0 {
			t.Fatalf("view = %+v, progress = %+v", v, v.Progress)
		}
		events, err := h.Events("demo", "main", 0)
		if err != nil || !reflect.DeepEqual(before, events) {
			t.Fatalf("side request changed the transcript: %+v, %v", events, err)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("asked %d times by the second tick, want 2", calls.Load())
		}
		close(finish)
		synctest.Wait()
		select {
		case err := <-stopped:
			if err != context.Canceled {
				t.Fatalf("pending estimate ended with %v, want cancellation", err)
			}
		default:
			t.Fatal("turn ended without canceling its pending estimate")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		v = view(t, h, "demo", "main")
		if v.State != model.StateIdle || calls.Load() != 2 || v.Progress == nil || v.Progress.Percent != 40 {
			t.Fatalf("after finish: %d calls, state %s, progress %+v", calls.Load(), v.State, v.Progress)
		}
		cost, err := h.Cost("demo")
		if err != nil || cost.Total != 0.25 || cost.ProgressCost != 0.25 || len(cost.Top) != 0 {
			t.Fatalf("cost = %+v, %v", cost, err)
		}
		if err := h.Send("demo", model.User, "main", "/clear"); err != nil {
			t.Fatal(err)
		}
		if view(t, h, "demo", "main").Progress != nil {
			t.Fatal("clear kept the old conversation's estimate")
		}
	})
}

func TestProgressOffOnlyAsksOnDemandAndDiscardsLateAnswers(t *testing.T) {
	p := 39
	start, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
	f := progressAgent{fake: &fake{script: func(context.Context, agent.Request) agent.Result {
		return agent.Result{Tools: 1}
	}}, estimate: func(ctx context.Context) (agent.ProgressEstimate, error) {
		start <- struct{}{}
		<-ctx.Done()
		canceled <- struct{}{}
		return agent.ProgressEstimate{Percent: &p, Left: "late answer"}, nil
	}}
	h := progressHub(t, f, "off")
	if err := h.OpenSession("demo", model.User, "main", "first"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "main", model.StateIdle)
	before, _ := h.Events("demo", "main", 0)
	if f.requests()[0].WatchProgress != nil || len(start) != 0 || view(t, h, "demo", "main").Progress != nil {
		t.Fatal("automatic progress is off")
	}
	done := make(chan error, 1)
	go func() { _, err := h.RefreshProgress(context.Background(), "demo", "main"); done <- err }()
	eventually(t, "manual estimate", func() bool { return len(start) == 1 })
	mid, _ := h.Events("demo", "main", 0)
	if !reflect.DeepEqual(before, mid) {
		t.Fatal("manual estimate changed the transcript")
	}
	if err := h.Send("demo", model.User, "main", "next work"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "estimate cancellation", func() bool { return len(canceled) == 1 && len(done) == 1 })
	if <-done == nil || view(t, h, "demo", "main").Progress != nil {
		t.Fatal("a canceled estimate became visible")
	}
}
