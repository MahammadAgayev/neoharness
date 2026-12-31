package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/lua"
	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// openBuffer is the buffer an action draws in a TUI, and its text.
func openBuffer(t *testing.T, e *lua.Engine, project, action string) (*protocol.UIBuffer, string) {
	t.Helper()
	out, err := e.Call(scripting.Ctx{Project: project, Session: firstSession, UI: true}, action, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply, ok := out.(protocol.UIReply)
	if !ok || len(reply.Effects) != 1 || reply.Effects[0].Buffer == nil {
		t.Fatalf("%s gave %+v, want one buffer", action, out)
	}
	buf := reply.Effects[0].Buffer
	var text strings.Builder
	for _, row := range buf.Lines {
		for _, s := range row.Spans {
			text.WriteString(s.Text)
		}
		text.WriteString("\n")
	}
	return buf, text.String()
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the buffer lacks %q:\n%s", want, text)
		}
	}
}

// twoAPIs opens two folders named api, with a turn paid in the first.
func twoAPIs(t *testing.T) (*Server, string) {
	t.Helper()
	h := newServer(t, &fake{script: func(context.Context, agent.Request) agent.Result {
		return agent.Result{Text: "ok", Model: "claude-opus-5-5[1m]", Cost: 1.5}
	}})
	root := t.TempDir()
	work := openFolder(t, h, mkdir(t, root, "work", "api"))
	openFolder(t, h, mkdir(t, root, "private", "api"))
	if err := h.Send(work, protocol.User, firstSession, "go"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the paid turn", func() bool { c, _ := h.Cost(work); return c.Total == 1.5 && len(c.Top) == 1 })
	return h, work
}

func TestTheCostPlugin(t *testing.T) {
	h, work := twoAPIs(t)
	e := testPlugins(t, h, `neoharness.use("cost")`)
	buf, text := openBuffer(t, e, work, "cost")
	week := ""
	for i := 13; i >= 0; i-- {
		week += time.Now().AddDate(0, 0, -i).Format("Mon")[:2] + " "
	}
	has(t, text, "\n"+strings.Repeat("   ", 13)+"██ \n"+week+"\n", "$1.50 in all    $1.50 today    $1.50 last 14 days", "██", "by session\nbuilder  ━━━━", "opus-5-5 1m",
		"turns that cost the most\nbuilder  "+time.Now().Format("Jan 2 15:"), "since "+time.Now().Format("Jan 2")+",")
	if strings.Contains(text, "by project") || buf.Title != "cost" {
		t.Errorf("one project's cost has %q:\n%s", buf.Title, text)
	}
	opens := 0
	for _, row := range buf.Lines {
		if row.Enter != nil && row.Enter.Cmd == "b builder" {
			opens++
		}
	}
	if opens != 2 {
		t.Errorf("%d rows open the session, want its bar and its turn", opens)
	}
	buf, text = openBuffer(t, e, work, "cost.all")
	has(t, text, "by project\nwork/api  ━", "work/api · builder")
	if buf.Title != "cost of every project" {
		t.Errorf("title = %q", buf.Title)
	}
}

func TestTheCostPluginWithNothingSpent(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	_, text := openBuffer(t, testPlugins(t, h, `neoharness.use("cost")`), "demo", "cost")
	has(t, text, "nothing spent yet")
}

// :sessions all is not a plugin, so a config that clears them keeps it.
func TestTheProjectsBufferNeedsNoPlugin(t *testing.T) {
	h, work := twoAPIs(t)
	e := testPlugins(t, h, `neoharness.plugins.clear()`)
	if got := e.UI().Commands["sessions all"]; got != "sessions.all" {
		t.Errorf(":sessions all runs %q", got)
	}
	_, text := openBuffer(t, e, work, "sessions.all")
	has(t, text, "work/api  ", "private/api  ", "builder  now")
	if _, err := e.Call(scripting.Ctx{Project: work}, "sessions.all", nil); err == nil {
		t.Error("with no TUI there is nowhere to draw it")
	}
}
