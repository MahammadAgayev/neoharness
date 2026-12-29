package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/script"
)

type askingAgent struct {
	*fake
	answer func(context.Context, agent.AskRequest) (agent.AskResult, error)
}

func (f askingAgent) Ask(ctx context.Context, req agent.AskRequest) (agent.AskResult, error) {
	return f.answer(ctx, req)
}

func askingServer(t *testing.T, f askingAgent, cfg Config) *Server {
	t.Helper()
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	cfg.Factory = func(string, entities.Workspace, entities.Session) agent.Agent { return f }
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	pinned(t, h, "demo")
	return h
}

func useProgress(t *testing.T, h *Server) {
	t.Helper()
	e, err := script.New(h, slog.New(slog.NewTextHandler(t.Output(), nil)), "", script.Source{Name: "test.lua", Text: `neoharness.use("progress")`})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
}

func progressText(v protocol.SessionView) string {
	var text strings.Builder
	for _, widget := range v.Widgets {
		if widget.Plugin == "progress" && widget.Place == "above_prompt" {
			for _, row := range widget.Rows {
				for _, span := range row {
					text.WriteString(span.Text)
				}
			}
		}
	}
	return text.String()
}

func TestReplacementRuntimeAttachesTimersToTheRunningTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		f := askingAgent{
			fake: &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
				req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
					Context: ctx, Conversation: "active", Model: "model-a",
				}})
				select {
				case <-finish:
				case <-ctx.Done():
				}
				return agent.Result{}
			}},
			answer: func(context.Context, agent.AskRequest) (agent.AskResult, error) {
				return agent.AskResult{JSON: json.RawMessage(`{"blocked":true,"reason":"waiting for input"}`)}, nil
			},
		}
		h := askingServer(t, f, Config{})
		e := testPlugins(t, h, `neoharness.use("progress")`)
		synctest.Wait()
		if err := h.Send("demo", protocol.User, firstSession, "run a slow turn"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		before := view(t, h, "demo", "builder")
		e.Close()
		testPlugins(t, h, `neoharness.use("blocked", {every = 1})`)
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		after := view(t, h, "demo", "builder")
		if after.Turn == "" || after.Turn != before.Turn || string(after.Plugins["blocked"]["reason"]) != `"waiting for input"` {
			t.Fatalf("replacement did not run the generic plugin in the same turn: %+v", after)
		}
		close(finish)
		synctest.Wait()
		if got := view(t, h, "demo", "builder").Plugins["blocked"]; len(got) != 0 {
			t.Fatalf("turn state remains: %v", got)
		}
	})
}

func TestShortTurnDoesNotAskForProgress(t *testing.T) {
	asked := make(chan struct{}, 1)
	f := askingAgent{
		fake: &fake{script: func(context.Context, agent.Request) agent.Result {
			return agent.Result{Tools: 1}
		}},
		answer: func(context.Context, agent.AskRequest) (agent.AskResult, error) {
			asked <- struct{}{}
			return agent.AskResult{}, nil
		},
	}
	h := askingServer(t, f, Config{})
	useProgress(t, h)
	if err := h.Send("demo", protocol.User, firstSession, "short work"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "builder", protocol.StateIdle)
	h.wg.Wait()
	if len(asked) != 0 {
		t.Fatal("a short turn asked for progress")
	}
}

func TestProgressShowsBeforeAnEstimateIsAvailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish, answer := make(chan struct{}), make(chan struct{})
		f := askingAgent{
			fake: &fake{script: func(ctx context.Context, _ agent.Request) agent.Result {
				select {
				case <-finish:
				case <-ctx.Done():
				}
				return agent.Result{}
			}},
			answer: func(ctx context.Context, _ agent.AskRequest) (agent.AskResult, error) {
				select {
				case <-answer:
					return agent.AskResult{JSON: json.RawMessage(`{}`)}, nil
				case <-ctx.Done():
					return agent.AskResult{}, ctx.Err()
				}
			},
		}
		h := askingServer(t, f, Config{})
		useProgress(t, h)
		synctest.Wait()
		if err := h.Send("demo", protocol.User, firstSession, "do the work"); err != nil {
			t.Fatal(err)
		}
		assertProgress := func(want string) {
			t.Helper()
			synctest.Wait()
			if got := progressText(view(t, h, "demo", "builder")); got != want {
				t.Fatalf("progress = %q, want %q", got, want)
			}
		}
		assertProgress("")
		time.Sleep(30 * time.Second)
		assertProgress("▱▱▱▱▱▱▱ estimating…")
		close(answer)
		assertProgress("▱▱▱▱▱▱▱ no estimate yet")
		close(finish)
		assertProgress("▰▰▰▰▰▰▰ 100%")
	})
}

func TestProgressDuringWorkStaysOutOfTheTranscript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		stopped := make(chan error, 1)
		prompts := make(chan string, 3)
		var calls atomic.Int32
		f := askingAgent{
			fake: &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
				active, stop := context.WithCancel(ctx)
				defer stop()
				req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
					Context: active, Conversation: "ses_first", Model: "model-a",
				}})
				select {
				case <-finish:
				case <-ctx.Done():
				}
				return agent.Result{Tools: 1, Model: "model-a", Conversation: "ses_first"}
			}},
			answer: func(ctx context.Context, req agent.AskRequest) (agent.AskResult, error) {
				prompts <- req.Prompt
				switch calls.Add(1) {
				case 1:
					return agent.AskResult{JSON: json.RawMessage(`{"percent":40,"left":"write the test"}`), Cost: 0.25}, nil
				case 2:
					return agent.AskResult{JSON: json.RawMessage(`{"percent":65,"left":"run the test"}`)}, nil
				}
				<-ctx.Done()
				stopped <- ctx.Err()
				return agent.AskResult{JSON: json.RawMessage(`{"percent":80,"left":"late answer"}`)}, nil
			},
		}
		h := askingServer(t, f, Config{})
		useProgress(t, h)
		synctest.Wait()
		if err := h.Send("demo", protocol.User, firstSession, "do the work"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		before, _ := h.Events("demo", "builder", 0)
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if calls.Load() != 0 {
			t.Fatal("asked for progress before 30 seconds")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		v := view(t, h, "demo", "builder")
		if got := progressText(v); got != "▰▰▰▱▱▱▱ ~40% · write the test" || v.State != protocol.StateRunning {
			t.Fatalf("state %s, progress %q", v.State, got)
		}
		events, err := h.Events("demo", "builder", 0)
		if err != nil || !reflect.DeepEqual(before, events) {
			t.Fatalf("side request changed the transcript: %+v, %v", events, err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() != 3 {
			t.Fatalf("asked %d times by the third tick, want 3", calls.Load())
		}
		first, second, third := <-prompts, <-prompts, <-prompts
		if strings.Contains(first, "write the test") ||
			!strings.Contains(second, "40%: write the test") ||
			!strings.Contains(third, "40%: write the test\n65%: run the test") {
			t.Fatalf("progress requests did not carry earlier results: %q, %q, %q", first, second, third)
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
		time.Sleep(9 * time.Second)
		synctest.Wait()
		v = view(t, h, "demo", "builder")
		if got := progressText(v); v.State != protocol.StateIdle || got != "▰▰▰▰▰▰▰ 100%" {
			t.Fatalf("after finish: state %s, progress %q", v.State, got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := progressText(view(t, h, "demo", "builder")); got != "" {
			t.Fatalf("10 seconds after finish: progress %q", got)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() != 3 {
			t.Fatalf("asked %d times after finish, want 3", calls.Load())
		}
		cost, err := h.Cost("demo")
		if err != nil || cost.Total != 0.25 || cost.PluginCosts["progress"] != 0.25 || len(cost.Top) != 0 {
			t.Fatalf("cost = %+v, %v", cost, err)
		}
		if err := h.Send("demo", protocol.User, firstSession, "new work"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := progressText(view(t, h, "demo", "builder")); got != "" {
			t.Fatalf("new turn retained old progress: %q", got)
		}
	})
}

func TestBackgroundWaitDoesNotStartTheTurnClockOrProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		background := make(chan struct{})
		ready := make(chan struct{})
		ended := make(chan error, 1)
		f := askingAgent{
			fake: &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
				if !req.Follow {
					select {
					case <-ctx.Done():
						return agent.Result{}
					case <-background:
					}
					return agent.Result{Conversation: "ses_first", Background: 1}
				}
				select {
				case <-ctx.Done():
					ended <- context.Cause(ctx)
					return agent.Result{}
				case <-ready:
				}
				req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
					Context: ctx, Conversation: req.Conversation, Model: "model-a",
				}})
				<-ctx.Done()
				ended <- context.Cause(ctx)
				return agent.Result{}
			}},
			answer: func(context.Context, agent.AskRequest) (agent.AskResult, error) {
				return agent.AskResult{JSON: json.RawMessage(`{"percent":45,"left":"read the results"}`)}, nil
			},
		}
		h := askingServer(t, f, Config{TurnTimeout: 40 * time.Second})
		useProgress(t, h)
		synctest.Wait()
		if err := h.Send("demo", protocol.User, firstSession, "start background work"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if got := progressText(view(t, h, "demo", "builder")); got == "" {
			t.Fatal("no progress before the session went into the background")
		}
		close(background)
		time.Sleep(time.Minute)
		synctest.Wait()
		v := view(t, h, "demo", "builder")
		if got := progressText(v); v.State != protocol.StateBackground || got != "" || len(ended) != 0 {
			t.Fatalf("background wait started the turn: state %s, progress %q", v.State, got)
		}
		close(ready)
		synctest.Wait()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		v = view(t, h, "demo", "builder")
		if got := progressText(v); v.State != protocol.StateRunning || got != "▰▰▰▱▱▱▱ ~45% · read the results" {
			t.Fatalf("active follow-up: state %s, progress %q", v.State, got)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		select {
		case why := <-ended:
			if why != errTurnTimeout {
				t.Fatalf("follow-up ended with %v, want turn timeout", why)
			}
		default:
			t.Fatal("the follow-up turn clock did not expire")
		}
		if got := progressText(view(t, h, "demo", "builder")); got != "" {
			t.Fatalf("progress after timeout = %q", got)
		}
		report := view(t, h, "demo", "builder").Plugins["progress"]["report"]
		if strings.Contains(string(report), `"done_at"`) {
			t.Fatalf("timeout marked progress complete: %s", report)
		}
	})
}

func TestPromptNotificationDoesNotWaitForTheServerLock(t *testing.T) {
	input := make(chan agent.Request, 1)
	f := askingAgent{fake: &fake{script: func(ctx context.Context, req agent.Request) agent.Result {
		input <- req
		<-ctx.Done()
		return agent.Result{}
	}}}
	h := askingServer(t, f, Config{})
	if err := h.Send("demo", protocol.User, firstSession, "do the work"); err != nil {
		t.Fatal(err)
	}
	req := <-input
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	sent := make(chan struct{})
	go func() {
		req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
			Context: ctx, Conversation: "ses_first",
		}})
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Fatal("prompt notification waited for the server lock")
	}
}

func TestIdleQuestionDiscardsLateAnswers(t *testing.T) {
	start, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
	f := askingAgent{fake: &fake{script: func(context.Context, agent.Request) agent.Result {
		return agent.Result{Tools: 1}
	}}, answer: func(ctx context.Context, _ agent.AskRequest) (agent.AskResult, error) {
		start <- struct{}{}
		<-ctx.Done()
		canceled <- struct{}{}
		return agent.AskResult{JSON: json.RawMessage(`{"percent":39,"left":"late answer"}`)}, nil
	}}
	h := askingServer(t, f, Config{})
	if err := h.Send("demo", protocol.User, firstSession, "first"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "builder", protocol.StateIdle)
	before, _ := h.Events("demo", "builder", 0)
	done := make(chan error, 1)
	go func() {
		_, err := h.AskConversation(context.Background(), protocol.PluginTarget{Project: "demo", Session: "builder"},
			"test", "What is left?", nil, time.Minute)
		done <- err
	}()
	eventually(t, "manual estimate", func() bool { return len(start) == 1 })
	mid, _ := h.Events("demo", "builder", 0)
	if !reflect.DeepEqual(before, mid) {
		t.Fatal("manual estimate changed the transcript")
	}
	if err := h.Send("demo", protocol.User, "builder", "next work"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "estimate cancellation", func() bool { return len(canceled) == 1 && len(done) == 1 })
	if <-done == nil {
		t.Fatal("a canceled estimate became visible")
	}
}
