package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

// fakeBackground answers a prompt with a turn that leaves a shell running.
// The shell then ends, and the fake starts a turn of its own, as opencode
// 2.4 does: with no word of either on ACP.
func fakeBackground(mode string, id any, out *json.Encoder) {
	update := func(u map[string]any) {
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "ses_test", "update": u}})
	}
	call := func(id, command string, meta map[string]any) {
		update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "name": "shell", "status": "pending"})
		update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "completed",
			"rawInput": map[string]any{"command": command}, "rawOutput": map[string]any{"metadata": meta}})
	}
	say := func(text string) {
		update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}})
	}
	call("t1", "make test", map[string]any{"status": "running", "shellID": "sh_1"})
	say("Started.")
	store("idle", false)
	if mode == "background-race" {
		store("assistant", true)
	}
	_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
	if mode == "background-long" {
		time.Sleep(time.Minute)
	}
	time.Sleep(300 * time.Millisecond)
	if mode == "background-silent" {
		store("idle", true)
		return
	}
	store("assistant", true)
	// A subagent's call is not the conversation's own turn.
	update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "sub", "name": "read", "status": "pending",
		"_meta": map[string]any{"opencode/child-session": map[string]any{"id": "ses_child"}}})
	call("t2", "git push", map[string]any{"status": "completed"})
	// Longer than quietWait: a quiet turn has not ended.
	time.Sleep(200 * time.Millisecond)
	say("Pushed.")
	store("idle", true)
}

// store sets the newest message the fake's API gives, and whether the shell
// ended.
func store(newest string, ended bool) {
	b, _ := json.Marshal(map[string]any{"newest": newest, "ended": ended, "at": time.Now().UnixMilli()})
	_ = os.WriteFile(os.Getenv("OC_FAKE_LOG")+".stored", b, 0o600)
}

func fakeStored() {
	b, _ := os.ReadFile(os.Getenv("OC_FAKE_LOG") + ".stored")
	var s struct {
		Newest string
		Ended  bool
		At     int64
	}
	_ = json.Unmarshal(b, &s)
	switch path := os.Args[len(os.Args)-1]; {
	case strings.Contains(path, "type=synthetic"):
		if s.Ended {
			fmt.Printf(`{"data":[{"type":"synthetic","time":{"created":%d},"metadata":{"shellID":"sh_1"}}]}`, s.At)
			return
		}
		fmt.Println(`{"data":[]}`)
	case strings.Contains(path, "limit=1"):
		fmt.Printf(`{"data":[{"type":%q,"time":{"created":%d}}]}`, s.Newest, s.At)
	default:
		fmt.Println(`{"data":{"cost":0.5}}`)
	}
}

func shortWaits(t *testing.T) {
	quiet, work := quietWait, workWait
	quietWait, workWait = 60*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { quietWait, workWait = quiet, work })
}

func startBackground(t *testing.T, mode string) (*Agent, agent.Request) {
	t.Helper()
	shortWaits(t)
	// Else each run of the fake's API takes a second to exit under -race.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	a, _ := fake(t, mode)
	res, err := a.Run(context.Background(), agent.Request{Prompt: "go", Cwd: work(t)})
	if err != nil || res.Text != "Started." || res.Background != 1 {
		t.Fatalf("the turn = %+v, %v; want 1 in the background", res, err)
	}
	return a, agent.Request{Follow: true, Cwd: work(t), Conversation: "ses_test", Resume: true}
}

// The turn opencode starts when background work ends shows as any other. In
// the race the work ends just as the turn that started it does.
func TestFollowShowsTheTurnAfterBackgroundWork(t *testing.T) {
	for _, mode := range []string{"background", "background-race"} {
		t.Run(mode, func(t *testing.T) {
			a, req := startBackground(t, mode)
			var kinds []string
			req.OnEvent = func(e agent.Event) {
				switch e.Kind {
				case agent.KindPromptStarted, agent.KindToolStart, agent.KindAssistantText:
					kinds = append(kinds, strings.TrimSpace(e.Kind.String()+" "+e.Detail+e.Text))
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := a.Run(ctx, req)
			if err != nil || res.Text != "Pushed." || res.Tools != 1 || res.Background != 0 || res.ExitCode != 0 || res.Cost != 0.5 {
				t.Fatalf("follow = %+v, %v", res, err)
			}
			if len(kinds) != 3 || !strings.Contains(kinds[1], "git push") || !strings.Contains(kinds[2], "Pushed.") {
				t.Fatalf("events = %q", kinds)
			}
		})
	}
}

func TestFollowEndsWhenWorkEndsWithNoTurnAfterIt(t *testing.T) {
	a, req := startBackground(t, "background-silent")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if res, err := a.Run(ctx, req); err != nil || ctx.Err() != nil || res.Background != 0 || res.Text != "" {
		t.Fatalf("follow = %+v, %v, %v", res, err, ctx.Err())
	}
}

// A message from the person stops the wait only; the work runs on.
func TestAMessageTakesOverFromAFollow(t *testing.T) {
	a, req := startBackground(t, "background-long")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	res, err := a.Run(ctx, req)
	if err != nil || res.Background != 1 {
		t.Fatalf("follow = %+v, %v", res, err)
	}
	if c, ok := a.p.pool.Take("ses_test", ""); !ok || !c.Busy() {
		t.Fatal("the process should wait for the next turn, busy")
	} else {
		c.Kill()
	}
}
