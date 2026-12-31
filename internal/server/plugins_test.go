package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/lua"
	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func widgetText(v protocol.SessionView, place string) string {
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
	h := newServer(t, &fake{})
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
		if _, err := e.Call(scripting.Ctx{Project: "demo", Kind: "event", UI: true}, "ui.back", map[string]any{"away": away}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string) protocol.UIReply {
		t.Helper()
		out, err := e.Call(scripting.Ctx{Project: "demo", Session: firstSession, UI: true}, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.(protocol.UIReply)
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
	h := newServer(t, f)
	pinned(t, h, "demo")
	testFilePlugin(t, h, "../lua/builtin/optional/todo.lua")
	if err := h.Send("demo", protocol.User, firstSession, "go"); err != nil {
		t.Fatal(err)
	}
	widgetsShow(t, h, "above_prompt", "0 of 2 · Write the parser\n● Write the parser\n○ Ship")
	widgetsShow(t, h, "session_row", "0 of 2 · Write the parser")
	widgetsShow(t, h, "view:todo", "○ Ship")
	close(done)
	stateIs(t, h, "demo", firstSession, protocol.StateIdle)
}

func TestTheStatusLineWarnsOfAFullContext(t *testing.T) {
	h := newServer(t, &fake{})
	h.mu.Lock()
	h.cfg.Agent = "claude"
	h.cfg.Agents = map[string]Defaults{"claude": {ContextWindow: 1000}}
	h.mu.Unlock()
	pinned(t, h, "demo")
	testPlugins(t, h, `neoharness.o.compactwarn = 80; neoharness.use("statusline", { full = true }); neoharness.use("progress", { place = "statusline" })`)
	set := func(context, reported int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		ws, th, err := h.lookup("demo", firstSession)
		if err != nil {
			t.Fatal(err)
		}
		th.t.Model, th.t.Context, th.branch = "claude-opus-5[1m]", context, "main"
		th.t.ModelContextWindow = reported
		h.changed(ws, th)
	}
	set(650, 1000)
	widgetsShow(t, h, "statusline", " · main · opus-5 1m · ctx 65%\n")
	set(420, 600)
	widgetsShow(t, h, "statusline", "ctx 70% · model limit 600 < 1000")
	set(820, 1000)
	widgetsShow(t, h, "statusline", "ctx 82% · /compact")
	widgetsHide(t, h, "statusline", "model limit")
	if err := h.SetPluginState(protocol.PluginTarget{Project: "demo", Session: firstSession}, "progress", "report", "conversation", json.RawMessage(fmt.Sprintf(`{"live":true,"done_at":%d,"results":[{"percent":45,"left":"run tests"}]}`, time.Now().Unix()))); err != nil {
		t.Fatal(err)
	}
	widgetsShow(t, h, "statusline", " 100%")
}

func TestReloadedPluginsTakeTheirWidgetsWithThem(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	e := testPlugins(t, h, `neoharness.use("statusline")`)
	widgetsShow(t, h, "statusline", firstSession)
	e.Close()
	testPlugins(t, h, ``)
	widgetsHide(t, h, "statusline", firstSession)
}

func TestASessionLearnsWhatChangedInItsDocuments(t *testing.T) {
	// git commit starts its maintenance after the commit shows in the log, and
	// that writes in the test's folder while it goes.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "maintenance.auto")
	t.Setenv("GIT_CONFIG_VALUE_0", "false")
	var dir string
	prompts := make(chan string, 1)
	f := &fake{}
	f.script = func(_ context.Context, req agent.Request) agent.Result {
		prompts <- req.Prompt
		if req.Prompt == "write it" {
			path := filepath.Join(dir, "plan.md")
			req.OnEvent(agent.Event{Kind: agent.KindToolStart, Tool: "Write", ID: "1", Detail: path})
			if err := os.WriteFile(path, []byte("# Plan\n\nfirst\n"), 0o644); err != nil {
				t.Error(err)
			}
			req.OnEvent(agent.Event{Kind: agent.KindToolDone, Tool: "Write", ID: "1"})
		}
		return agent.Result{Text: "ok"}
	}
	h := newServer(t, f)
	pinned(t, h, "demo")
	dir = filepath.Join(store.Dir("demo"), "artifacts")
	h.SetTurnContext(testFilePlugin(t, h, "../lua/builtin/wip/artifact.lua").TurnContext)
	say := func(session, text string) string {
		t.Helper()
		if err := h.Send("demo", protocol.User, session, text); err != nil {
			t.Fatal(err)
		}
		got := <-prompts
		stateIs(t, h, "demo", session, protocol.StateIdle)
		return got
	}
	log := func(want string) {
		t.Helper()
		eventually(t, "git log is "+want, func() bool {
			out, _ := exec.Command("git", "-C", dir, "log", "--format=%s").Output()
			return strings.Join(strings.Fields(string(out)), " ") == want
		})
	}
	if got := say(firstSession, "write it"); got != "write it" {
		t.Fatalf("a session with no documents got %q", got)
	}
	log(firstSession)
	if got := say(firstSession, "same"); got != "same" {
		t.Fatalf("its own text came back as a change: %q", got)
	}
	path := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := say(firstSession, "go on")
	for _, want := range []string{"plan.md changed since you last saw it", "-first\n+second", "go on"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the prompt after an edit has no %q:\n%s", want, got)
		}
	}
	log(firstSession + " " + firstSession)
	if got := say(firstSession, "again"); got != "again" {
		t.Fatalf("a change came twice: %q", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := say(firstSession, "and now"); !strings.Contains(got, "plan.md is gone") {
		t.Fatalf("the prompt after a delete = %q", got)
	}
	// The commit of the last turn must end before the test's folder goes.
	log(firstSession + " " + firstSession + " " + firstSession)
}

func TestArtifactsListsTheNewestDocumentFirst(t *testing.T) {
	h := newServer(t, &fake{})
	pinned(t, h, "demo")
	e := testFilePlugin(t, h, "../lua/builtin/wip/artifact.lua")
	pick := func() protocol.UIReply {
		t.Helper()
		out, err := e.Call(scripting.Ctx{Project: "demo", Session: firstSession, UI: true}, "artifacts", nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.(protocol.UIReply)
	}
	if r := pick(); r.Prompt != nil || len(r.Effects) != 1 || r.Effects[0].Notice != "no documents yet" {
		t.Fatalf(":artifacts with none gave %+v", r)
	}
	dir := filepath.Join(store.Dir("demo"), "artifacts")
	for i, text := range []string{"# The plan\n# Two\n", "no title\n"} {
		path := filepath.Join(dir, []string{"plan.md", "notes.md"}[i])
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-5) * time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	r := pick()
	if r.Prompt == nil || len(r.Prompt.Items) != 2 || r.Prompt.Items[0].ID != "notes.md" ||
		r.Prompt.Items[1].ID != "plan.md" || r.Prompt.Items[1].Detail != "The plan" {
		t.Fatalf(":artifacts gave %+v", r.Prompt)
	}
}

func TestAPluginThatReturnsARendererGoesToTheTUI(t *testing.T) {
	h := newServer(t, &fake{})
	e := testLuaPlugin(t, h, "draw", []byte(`return { ft = "markdown", marks = function() return {} end }`))
	if r := e.UI().Renderers; len(r) != 1 || !strings.Contains(r["markdown"], `ft = "markdown"`) {
		t.Fatalf("renderers = %v", r)
	}
}

func testFilePlugin(t *testing.T, h *Server, path string) *lua.Engine {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return testLuaPlugin(t, h, strings.TrimSuffix(filepath.Base(path), ".lua"), src)
}

func testLuaPlugin(t *testing.T, h *Server, name string, src []byte) *lua.Engine {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", name+".lua"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := lua.New(h, slog.New(slog.NewTextHandler(t.Output(), nil)), dir, lua.Source{Name: "init.lua", Text: `neoharness.use("` + name + `")`})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}
