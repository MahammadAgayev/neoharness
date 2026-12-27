package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/script"
)

func widgetText(v model.SessionView, place string) string {
	var out strings.Builder
	for _, w := range v.Widgets {
		if w.Place != place {
			continue
		}
		for _, row := range append(w.Rows, w.Right) {
			for _, s := range row {
				out.WriteString(s.Text)
			}
			out.WriteString("\n")
		}
	}
	return out.String()
}

func widgetsShow(t *testing.T, h *Server, place, want string) {
	t.Helper()
	eventually(t, place+" shows "+want, func() bool { return strings.Contains(widgetText(view(t, h, "demo", firstSession), place), want) })
}

func widgetsHide(t *testing.T, h *Server, place, text string) {
	t.Helper()
	eventually(t, place+" hides "+text, func() bool { return !strings.Contains(widgetText(view(t, h, "demo", firstSession), place), text) })
}

func TestTheRecapShowsAfterAwayUntilItCloses(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	e := testPlugins(t, h, `neoharness.use("recap")`)
	recap := func(text string) {
		t.Helper()
		if err := toolRecap(e, firstSession, text); err != nil {
			t.Fatal(err)
		}
	}
	back := func(away float64) {
		t.Helper()
		if _, err := e.Call(script.Ctx{Project: "demo", Kind: "event", UI: true}, "ui.back", map[string]any{"away": away}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string) model.UIReply {
		t.Helper()
		out, err := e.Call(script.Ctx{Project: "demo", Session: firstSession, UI: true}, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.(model.UIReply)
	}
	if r := run("recap"); len(r.Effects) != 1 || r.Effects[0].Notice != "no recap yet" {
		t.Fatalf(":recap with none gave %+v", r)
	}
	recap("Cache added.")
	back(30)
	run("recap.widget.1.close")
	if got := widgetText(view(t, h, "demo", firstSession), "above_prompt"); got != "" {
		t.Fatalf("a short break showed %q", got)
	}
	recap("Docs updated.")
	back(130)
	widgetsShow(t, h, "above_prompt", "※ recap: Docs updated.")
	run("recap.widget.1.close")
	widgetsHide(t, h, "above_prompt", "Docs")
	run("recap")
	widgetsShow(t, h, "above_prompt", "Docs updated.")
	for _, a := range e.Actions() {
		if strings.Contains(a.Name, "widget.") {
			t.Fatalf("the list of actions names %s", a.Name)
		}
	}
}

func TestTheTodoListShowsInEveryPlace(t *testing.T) {
	done := make(chan struct{})
	f := &fake{}
	f.script = func(_ context.Context, req agent.Request) agent.Result {
		req.OnEvent(agent.Event{Kind: agent.KindTodo, ID: "1", Text: "Write the parser", State: agent.TodoActive})
		req.OnEvent(agent.Event{Kind: agent.KindTodo, ID: "2", Text: "Ship", State: agent.TodoPending})
		<-done
		return agent.Result{Text: "ok"}
	}
	h := newHub(t, f)
	pinned(t, h, "demo")
	testPlugins(t, h, `neoharness.use("todo")`)
	if err := h.Send("demo", model.User, firstSession, "go"); err != nil {
		t.Fatal(err)
	}
	widgetsShow(t, h, "above_prompt", "0 of 2 · Write the parser\n● Write the parser\n○ Ship")
	widgetsShow(t, h, "session_row", "0 of 2 · Write the parser")
	widgetsShow(t, h, "view:todo", "○ Ship")
	close(done)
	stateIs(t, h, "demo", firstSession, model.StateIdle)
}

func TestTheStatusLineWarnsOfAFullContext(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	testPlugins(t, h, `neoharness.o.compactwarn = 80; neoharness.use("statusline", { full = true }); neoharness.use("progress", { place = "statusline" })`)
	set := func(context int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		ws, th, err := h.lookup("demo", firstSession)
		if err != nil {
			t.Fatal(err)
		}
		th.t.Model, th.t.Context, th.t.ContextWindow, th.branch = "claude-opus-5[1m]", context, 1000, "main"
		h.changed(ws, th)
	}
	set(700)
	widgetsShow(t, h, "statusline", " · main · opus-5 1m · ctx 70%\n")
	set(820)
	widgetsShow(t, h, "statusline", "ctx 82% · /compact")
	if err := h.SetPluginState(model.PluginTarget{Project: "demo", Session: firstSession}, "progress", "estimate", "session", json.RawMessage(`{"percent":45,"left":"run tests"}`)); err != nil {
		t.Fatal(err)
	}
	widgetsShow(t, h, "statusline", " ~45% · run tests")
}

func TestReloadedPluginsTakeTheirWidgetsWithThem(t *testing.T) {
	h := newHub(t, &fake{})
	pinned(t, h, "demo")
	e := testPlugins(t, h, `neoharness.use("statusline")`)
	widgetsShow(t, h, "statusline", firstSession)
	e.Close()
	testPlugins(t, h, ``)
	widgetsHide(t, h, "statusline", firstSession)
}

func TestAPluginThatReturnsARendererGoesToTheTUI(t *testing.T) {
	h := newHub(t, &fake{})
	e := testPlugins(t, h, `neoharness.use("markdown"); neoharness.use("todo")`)
	if r := e.UI().Renderers; len(r) != 1 || !strings.Contains(r["markdown"], "function M.marks") {
		t.Fatalf("renderers = %v", r)
	}
}
