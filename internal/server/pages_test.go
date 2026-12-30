package server

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/script"
)

// openPage is the page an action draws in a TUI, and its text.
func openPage(t *testing.T, e *script.Engine, project, action string) (*protocol.UIPage, string) {
	t.Helper()
	out, err := e.Call(script.Ctx{Project: project, Session: firstSession, UI: true}, action, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply, ok := out.(protocol.UIReply)
	if !ok || len(reply.Effects) != 1 || reply.Effects[0].Page == nil {
		t.Fatalf("%s gave %+v, want one page", action, out)
	}
	page := reply.Effects[0].Page
	var text strings.Builder
	for _, row := range page.Rows {
		for _, s := range row.Spans {
			text.WriteString(s.Text)
		}
		text.WriteString("\n")
	}
	return page, text.String()
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the page lacks %q:\n%s", want, text)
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
	page, text := openPage(t, e, work, "cost")
	week := ""
	for i := 13; i >= 0; i-- {
		week += time.Now().AddDate(0, 0, -i).Format("Mon")[:2] + " "
	}
	has(t, text, "\n"+strings.Repeat("   ", 13)+"██ \n"+week+"\n", "$1.50 in all    $1.50 today    $1.50 last 14 days", "██", "by session\nbuilder  ━━━━", "opus-5-5 1m",
		"turns that cost the most\nbuilder  "+time.Now().Format("Jan 2 15:"), "since "+time.Now().Format("Jan 2")+",")
	if strings.Contains(text, "by project") || page.Title != "cost" {
		t.Errorf("one project's cost has %q:\n%s", page.Title, text)
	}
	opens := 0
	for _, row := range page.Rows {
		if row.Enter != nil && row.Enter.Cmd == "b builder" {
			opens++
		}
	}
	if opens != 2 {
		t.Errorf("%d rows open the session, want its bar and its turn", opens)
	}
	page, text = openPage(t, e, work, "cost.all")
	has(t, text, "by project\nwork/api  ━", "work/api · builder")
	if page.Title != "cost of every project" {
		t.Errorf("title = %q", page.Title)
	}
}

func TestTheCostPluginWithNothingSpent(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	_, text := openPage(t, testPlugins(t, h, `neoharness.use("cost")`), "demo", "cost")
	has(t, text, "nothing spent yet")
}

// The projects page is a core plugin: a config that clears the list keeps it.
func TestTheProjectsPlugin(t *testing.T) {
	h, work := twoAPIs(t)
	if err := h.OpenSession(work, protocol.User, "old", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Resolve(work, protocol.User, "old"); err != nil {
		t.Fatal(err)
	}
	pin := h.workspaces[work].p.Pin
	t.Setenv("HOME", strings.TrimSuffix(pin, string(os.PathSeparator)+"api"))
	// Two that nobody used stay in the order they were made.
	for _, name := range []string{"zoo", "ant"} {
		if err := h.CreateWorkspace(name, mkdir(t, t.TempDir(), name)); err != nil {
			t.Fatal(err)
		}
		delete(h.workspaces[name].sessions, firstSession)
	}
	page, text := openPage(t, testPlugins(t, h, `neoharness.plugins.clear()`), work, "sessions.all")
	if strings.Index(text, "zoo") > strings.Index(text, "ant") {
		t.Errorf("unused projects changed order:\n%s", text)
	}
	has(t, text, "work/api  ~"+string(os.PathSeparator)+"api\n", "private/api  ", "builder  now", "  1 resolved")
	if strings.Index(text, "work/api") > strings.Index(text, "private/api") {
		t.Errorf("the project used last should come first:\n%s", text)
	}
	if first := page.Rows[0].Spans[0]; !first.Bold {
		t.Error("the open project should stand out")
	}
	if row := page.Rows[1]; row.State != protocol.StateIdle || row.Spans[0].Field != "glyph" {
		t.Errorf("a session's row = %+v", row)
	}
}
