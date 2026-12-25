package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func (h *neoharness) setWaits(ws ...model.Wait) {
	h.hub.waits = ws
	h.a.apply(model.Update{Kind: model.UpdateWaits, Waits: ws})
	h.a.draw()
}

func demoWaits() []model.Wait {
	at := time.Now().Add(-time.Minute)
	return []model.Wait{
		{Workspace: "demo", Thread: "api-tests", Kind: model.WaitPermission, ID: "p1", Text: "Bash: go test ./...", Since: at},
		{Workspace: "demo", Thread: "auth-refactor", Kind: model.WaitQuestion, ID: "q1", Text: "Which branch?", Since: at.Add(time.Second)},
	}
}

func TestTheCommandLineCountsTheProjectsWaits(t *testing.T) {
	h := start(t)
	h.openDemo()
	_, H := h.s.Size()
	h.setWaits(append(demoWaits(), model.Wait{Workspace: "ops", Thread: "deploy", Kind: model.WaitFailed, ID: "failed", Text: "exit 1"})...)
	if !strings.Contains(h.line(H-1), "◆ 2 waiting") || h.fgAt("◆ 2 waiting") != fgOf(h.a.th.Wait) {
		t.Fatalf("the command line should count this project's waits, in wait ink:\n%s", h.line(H-1))
	}
	h.setWaits()
	if strings.Contains(h.line(H-1), "waiting") {
		t.Fatal("no waits, no count")
	}
}

func TestBracketQWalksTheWaitsListOldestFirst(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(demoWaits()...)
	h.press("]q")
	if h.a.cur.Buf.Thread != "api-tests" || !h.a.cur.Follow {
		t.Fatalf("]q should open the oldest wait at its card, got %q", h.a.cur.Buf.Thread)
	}
	h.press("]q")
	if h.a.cur.Buf.Thread != "auth-refactor" {
		t.Fatalf("]q again should go to the next, got %q", h.a.cur.Buf.Thread)
	}
	h.press("]q")
	if h.a.cur.Buf.Thread != "auth-refactor" || !strings.Contains(h.a.notice, "no more waits") {
		t.Fatalf("past the last, ]q stays and says so: %q", h.a.notice)
	}
	h.press("[q")
	if h.a.cur.Buf.Thread != "api-tests" {
		t.Fatal("[q should go back")
	}
	h.press(":cn", "<CR>")
	if h.a.cur.Buf.Thread != "auth-refactor" {
		t.Fatal(":cn is ]q")
	}
	h.press(":cp", "<CR>")
	if h.a.cur.Buf.Thread != "api-tests" {
		t.Fatal(":cp is [q")
	}
	h.setWaits()
	h.a.cur.Follow = true
	h.press(":waits", "<CR>")
	if !h.a.cur.Follow {
		t.Fatal(":waits stops the chat from following")
	}
	h.press("]q")
	if !strings.Contains(h.a.notice, "nothing waits") {
		t.Fatalf("an empty list says so: %q", h.a.notice)
	}
}

// :waits, :copen and <leader>pq open the waits list as a picker. <CR>
// jumps, <C-d> dismisses a failure; a permission is answered instead.
func TestWaitsOpensTheListWhereEnterJumpsAndCtrlDDismisses(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(append(demoWaits(), model.Wait{Workspace: "demo", Thread: "api-tests", Kind: model.WaitFailed, ID: "failed", Text: "exit status 1", Since: time.Now()})...)
	for _, keys := range [][]string{{":copen", "<CR>"}, {":waits", "<CR>"}, {" pq"}} {
		h.press(keys...)
		if h.a.picker == nil || !h.a.picker.waits {
			t.Fatalf("%v should open the waits list", keys)
		}
		h.press("<Esc>")
	}
	h.press(":waits", "<CR>")
	h.see("◆ api-tests")
	h.see("permission · Bash: go test ./...")
	h.see("question · Which branch?")
	h.see("failed · exit status 1")
	if h.fgAt("✗ api-tests") != fgOf(h.a.th.Alert) {
		t.Fatal("a failure is in alert")
	}
	h.press("<Tab>", "<CR>")
	if h.a.cur.Buf.Thread != "auth-refactor" {
		t.Fatalf("<CR> should jump to the wait on the row, got %q", h.a.cur.Buf.Thread)
	}
	h.press(":waits", "<CR>", "<Tab>", "<Tab>", "<C-d>")
	if !slices.Equal(h.hub.dismissed, []string{"demo/api-tests/failed"}) {
		t.Fatalf("<C-d> should dismiss the failure, got %v", h.hub.dismissed)
	}
	h.press("<Tab>", "<C-d>")
	if len(h.hub.dismissed) != 1 || !strings.Contains(h.a.notice, "answer") {
		t.Fatalf("a permission is answered, not dismissed: %v %q", h.hub.dismissed, h.a.notice)
	}
}

// The waits list follows the hub while it is open: a new wait comes in its
// place, one that goes stays where it was, muted, until the list closes,
// and the cursor stays on its row.
func TestTheWaitsListMovesOnlyWhenTheHubDoes(t *testing.T) {
	h := start(t)
	h.openDemo()
	ws := demoWaits()
	h.setWaits(ws...)
	h.press(":waits", "<CR>", "<Tab>")
	failed := model.Wait{Workspace: "demo", Thread: "deploy", Kind: model.WaitFailed, ID: "failed", Text: "exit 1", Since: time.Now()}
	h.setWaits(failed, ws[1])
	p := h.a.picker
	var got []string
	for _, it := range p.items {
		got = append(got, fmt.Sprintf("%s %v", it.label, it.done))
	}
	if strings.Join(got, ", ") != "api-tests true, deploy false, auth-refactor false" {
		t.Fatalf("rows = %v", got)
	}
	if p.items[p.sel].label != "auth-refactor" {
		t.Fatalf("the cursor left its row: %q", p.items[p.sel].label)
	}
	if h.fgAt("◆ api-tests") != fgOf(h.a.th.Fg3) {
		t.Fatal("a wait that went is muted")
	}
	h.press("<Esc>", ":waits", "<CR>")
	if len(h.a.picker.items) != 2 {
		t.Fatal("a muted row goes when the list closes")
	}
}

// A question card starts with the question itself, with no label that only
// repeats its kind.
func TestAQuestionCardStartsWithTheQuestion(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setThread("api-tests", func(v *model.ThreadView) {
		v.State, v.Waiting, v.QuestionID = model.StateWaiting, "Bump every dependency now?", "q1"
	})
	ws := demoWaits()
	ws[0].Kind = model.WaitQuestion
	h.setWaits(ws...)
	h.press("]q")
	h.a.draw()
	if strings.Contains(h.screen(), "┃ question") {
		t.Fatalf("the card has no kind label:\n%s", h.screen())
	}
	h.see("┃ Bump every dependency now?")
}

// The terminal's title names the project, with a ◆ while something in it
// waits, and is sent only when it changes.
func TestTheTerminalTitleSaysThatTheProjectWaits(t *testing.T) {
	h := start(t)
	rec := &titles{Screen: h.a.s.Screen}
	h.a.s.Screen = rec
	h.a.title = ""
	h.openDemo()
	h.a.draw()
	h.setWaits(demoWaits()...)
	h.setWaits(demoWaits()[:1]...)
	h.setWaits(model.Wait{Workspace: "ops", Thread: "deploy", Kind: model.WaitFailed, ID: "failed"})
	if got := strings.Join(rec.set, ", "); got != "demo, ◆ demo, demo" {
		t.Fatalf("titles = %q", got)
	}
}

type titles struct {
	tcell.Screen
	set []string
}

func (t *titles) SetTitle(s string) { t.set = append(t.set, s) }

// :messages keeps each wait once, so what came and went can be read later.
func TestMessagesKeepsWhatWaited(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(demoWaits()...)
	h.setWaits(demoWaits()...)
	h.setWaits()
	h.press("<Esc>", "<Space>nh")
	h.see("api-tests: permission · Bash: go test ./...")
	n := 0
	for _, l := range h.a.messages {
		if strings.Contains(spansText(l.Spans), "permission · ") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the wait is in :messages %d times", n)
	}
}
