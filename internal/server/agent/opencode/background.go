package opencode

import (
	"context"
	"encoding/json"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
)

// ACP says neither that background work ended nor that a turn opencode
// started by itself did. opencode's stored messages say both: a synthetic
// message for work that ended, and an idle one after each turn. Reading them
// starts a process, so a follow does it only when the conversation is quiet.

// quietWait is how long a turn opencode started by itself is quiet before a
// look at whether it ended. Each look that finds it running doubles the wait,
// up to quietMax.
var (
	quietWait = 500 * time.Millisecond
	quietMax  = 10 * time.Second
)

// workWait is how often a follow looks for work that ended with no turn after it.
var workWait = time.Minute

// storedMessage is what a follow needs of a message opencode stored.
type storedMessage struct {
	Type string `json:"type"`
	Time struct {
		Created int64 `json:"created"`
	} `json:"time"`
	Metadata struct {
		ShellID string `json:"shellID"`
		ChildID string `json:"childID"`
	} `json:"metadata"`
}

// stored reads the conversation's newest messages, newest first.
func (a *Agent) stored(ctx context.Context, c *conn, req agent.Request, query string) ([]storedMessage, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	cfg, err := a.config(req)
	if err != nil {
		return nil, err
	}
	raw, err := a.sessionAPI(ctx, req.Cwd, cfg, "get", sessionPath(c.session)+"/message?order=desc&"+query)
	if err != nil {
		return nil, err
	}
	var reply struct{ Data []storedMessage }
	err = json.Unmarshal(raw, &reply)
	return reply.Data, err
}

// idle reports whether no turn runs in the conversation.
func (a *Agent) idle(ctx context.Context, c *conn, req agent.Request) (bool, error) {
	ms, err := a.stored(ctx, c, req, "limit=1")
	return len(ms) == 0 || ms[0].Type == "idle", err
}

// background is how much work runs on after a turn. Work whose end the turn
// did not read counts until opencode's own turn has read it.
func (a *Agent) background(ctx context.Context, c *conn, req agent.Request) int {
	var ms []storedMessage
	if len(c.work) > 0 {
		var err error
		if ms, err = a.stored(ctx, c, req, "limit=100&type=synthetic"); err != nil {
			return len(c.work)
		}
	}
	for _, m := range ms {
		for _, id := range []string{m.Metadata.ShellID, m.Metadata.ChildID} {
			// A subagent can run again, so an older end is not this one's.
			if at, ok := c.work[id]; ok && m.Time.Created >= at.UnixMilli() {
				delete(c.work, id)
			}
		}
	}
	if len(c.work) == 0 {
		// opencode's own turn can even end before this look; its lines wait.
		if idle, err := a.idle(ctx, c, req); err == nil && !idle || len(c.Lines()) > 0 {
			return 1
		}
	}
	return len(c.work)
}

// ownTurn reports whether m is part of a turn of the conversation itself: its
// subagents' calls come in the same stream.
func ownTurn(m message) bool {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Meta          struct {
				Child json.RawMessage `json:"opencode/child-session"`
			} `json:"_meta"`
		} `json:"update"`
		Meta struct {
			Child json.RawMessage `json:"opencode/child-session"`
		} `json:"_meta"`
	}
	if m.Method != "session/update" || json.Unmarshal(m.Params, &p) != nil || p.Update.Meta.Child != nil || p.Meta.Child != nil {
		return false
	}
	switch p.Update.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update", "plan":
		return true
	}
	return false
}

// follow waits for the conversation's background work to end and for the turn
// opencode then starts by itself.
func (a *Agent) follow(ctx context.Context, req agent.Request) agent.Result {
	c, ok := a.p.pool.Take(req.Conversation, "")
	if !ok {
		return agent.Result{}
	}
	acc := newAccumulator(req.OnEvent)
	acc.inTurn = true
	active, stopPrompt := context.WithCancel(ctx)
	defer stopPrompt()
	// stored says opencode stored the turn as ended; its last lines can still
	// be on the way.
	turned, stored, ended, exited := false, false, false, false
	wait := workWait
	if len(c.work) == 0 {
		wait = quietWait
	}
	look := time.NewTimer(wait)
	defer look.Stop()
	stopped, kill := ctx.Done(), (<-chan time.Time)(nil)
	for !ended && !exited {
		select {
		case line, open := <-c.Lines():
			if !open {
				exited = true
				break
			}
			var m message
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			own := ownTurn(m)
			if own {
				if !turned && req.OnEvent != nil {
					req.OnEvent(agent.Event{Kind: agent.KindPromptStarted, Prompt: &agent.Prompt{
						Context: active, Conversation: c.session, Model: c.model,
					}})
				}
				turned, stored, wait = true, false, quietWait
				look.Reset(wait)
			}
			switch {
			case m.Method == "session/request_permission" && len(m.ID) > 0:
				go a.permit(ctx, c, req, m)
			case m.Method != "" && len(m.ID) > 0:
				_ = c.fail(m.ID, -32601, "not supported")
			case own || turned && m.Method != "":
				acc.note(m)
			}
		case <-look.C:
			if stored {
				ended = true
				break
			}
			if turned {
				idle, err := a.idle(ctx, c, req)
				// With no way to tell, a quiet turn counts as ended.
				if stored = idle || err != nil && wait >= quietMax; stored {
					look.Reset(quietWait)
					break
				}
			} else {
				before := len(c.work)
				n := a.background(ctx, c, req)
				if n == 0 {
					a.p.pool.Put(c.session, c, idleFor)
					return agent.Result{}
				}
				if n != before && req.OnEvent != nil {
					req.OnEvent(agent.Event{Kind: agent.KindBackground, Background: n})
				}
			}
			if turned || len(c.work) == 0 {
				wait = min(max(wait, quietWait)*2, quietMax)
			}
			look.Reset(wait)
		case <-stopped:
			stopped = nil
			if !turned {
				// The person writes; their turn takes the process now.
				a.p.pool.Put(c.session, c, idleFor)
				return agent.Result{Background: max(len(c.work), 1)}
			}
			_ = c.notify("session/cancel", map[string]any{"sessionId": c.session})
			kill = time.After(interruptWait)
			wait = quietWait
			look.Reset(wait)
		case <-kill:
			kill = nil
			c.Kill()
		}
	}
	if exited && !turned {
		c.Kill()
		return agent.Result{}
	}
	stopPrompt()
	res := a.result(c, acc)
	_, pending := a.p.progressCostState(c.session)
	if total := a.settledCost(ctx, req, c.session, pending, acc.cost); total > 0 {
		res.Cost = a.p.turnCost(c.session, total)
	}
	a.keep(ctx, c, req, acc, &res, exited)
	return res
}
