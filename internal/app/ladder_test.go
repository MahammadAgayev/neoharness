package app

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func (h *neoharness) board() *editor.Window {
	for _, w := range h.a.ed.Root.Windows() {
		if w.Buf.Kind == buffers.KindSessions {
			return w
		}
	}
	return nil
}

func (h *neoharness) setSession(name string, f func(v *protocol.SessionView)) {
	v := h.a.srv.sessions[name]
	f(&v)
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
}

func TestNeedsYouRowsArePinnedOnTopWithWhatTheyNeed(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setSession("api-tests", func(v *protocol.SessionView) {
		v.State = protocol.StateWaiting
		v.Permission = &protocol.Permission{ID: "p1", Tool: "Bash", Detail: `psql -c "alter table"`}
	})
	head, row, detail, running := h.rowOf("waiting · 1"), h.rowOf("◆ api-tests"), h.rowOf("permission · Bash"), h.rowOf("running · 1")
	if head < 0 || row != head+1 || detail != row+1 || running < detail {
		t.Fatalf("the waiting session should be on top, with what it needs under it; rows %d %d %d %d:\n%s", head, row, detail, running, h.screen())
	}
	h.see(`permission · Bash  psql -c "alter table"`)
	if h.fgAt("permission · Bash") != styled.Foreground(h.a.th.Wait) || h.fgAt("psql -c") != styled.Foreground(h.a.th.Fg) {
		t.Fatal("the label is in wait, the command in fg, to be read")
	}
}

func TestAFailedSessionShowsFailedNotIdle(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setSession("api-tests", func(v *protocol.SessionView) { v.State = protocol.StateFailed })
	head, row := h.rowOf("failed · 1"), h.rowOf("✗ api-tests")
	if head < 0 || row != head+1 || row > h.rowOf("running · 1") {
		t.Fatalf("a failed session should be on top, in its own group:\n%s", h.screen())
	}
	if h.fgAt("✗ api-tests") != styled.Foreground(h.a.th.Alert) {
		t.Fatal("failed is in alert")
	}
	if strings.Contains(h.screen(), "idle · 2") {
		t.Fatal("a failed session is not idle")
	}
	h.press(":b api-tests", "<CR>", "<C-w>w")
	h.see("✗ failed")
	if h.fgAt("✗ failed") != styled.Foreground(h.a.th.Alert) {
		t.Fatal("a failure keeps its color in a winbar without focus")
	}
}

func TestBoardRowsShowNoIdleSnippetAndKShowsIt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setSession("api-tests", func(v *protocol.SessionView) { v.Reply = "Moved the store." })
	if strings.Contains(h.screen(), "Moved the store.") {
		t.Fatal("the board scans as names: no idle snippet")
	}
	h.press("<C-w>l")
	for h.a.ed.Line(h.a.ed.Cur).Item != "api-tests" {
		h.press("j")
	}
	h.press("K")
	_, H := h.s.Size()
	if !strings.Contains(h.line(H-1), "Moved the store.") {
		t.Fatalf("K should show the row's last reply, as Vim's hover:\n%s", h.screen())
	}
}

func TestABoardRowSettlesWithATintAndWaitsWhileYouAreOnTheBoard(t *testing.T) {
	c := startClocked(t)
	h := c.h
	h.openDemo()
	tinted := func(text string) bool {
		cells, w, ht := h.s.GetContents()
		x0 := h.board().Rect.X
		for y := 0; y < ht; y++ {
			row := []rune(h.line(y))[x0:]
			if i := strings.Index(string(row), text); i >= 0 {
				x := x0 + len([]rune(string(row)[:i]))
				_, bg, _ := cells[y*w+x].Style.Decompose()
				_, want, _ := h.a.th.CursorLine.Decompose()
				return bg == want
			}
		}
		t.Fatalf("%q is not on the board", text)
		return false
	}
	h.setSession("api-tests", func(v *protocol.SessionView) { v.State = protocol.StateRunning })
	if h.rowOf("api-tests") < h.rowOf("running · 2") || !tinted("api-tests") {
		t.Fatalf("a row that changes group moves there and settles with a tint:\n%s", h.screen())
	}
	c.run(2*time.Second, nil)
	if tinted("api-tests") {
		t.Fatal("the tint goes after 1.5 s")
	}

	h.press("<C-w>l")
	h.setSession("api-tests", func(v *protocol.SessionView) { v.State = protocol.StateIdle })
	if h.rowOf("○ api-tests") > h.rowOf("idle · ") && h.rowOf("idle · ") >= 0 {
		t.Fatalf("rows do not move while the cursor is on the board:\n%s", h.screen())
	}
	h.press("<C-w>h")
	if h.rowOf("○ api-tests") < h.rowOf("idle · 1") || !tinted("api-tests") {
		t.Fatalf("the row moves when the cursor leaves the board:\n%s", h.screen())
	}
}

func TestBoardRowsShowTheirTimeOnTheRight(t *testing.T) {
	c := startClocked(t)
	h := c.h
	h.openDemo()
	h.setSession("api-tests", func(v *protocol.SessionView) { v.Since = c.now.Add(-6 * 24 * time.Hour) })
	h.setSession("auth-refactor", func(v *protocol.SessionView) { v.Since = c.now.Add(-4*time.Minute - 10*time.Second) })
	b := h.board()
	for name, want := range map[string]string{"○ api-tests": "6d", "◉ auth-refactor": "4m"} {
		if !strings.Contains(h.screen(), name) {
			name = "● auth-refactor"
		}
		line := []rune(h.line(h.rowOf(name)))
		end := b.Rect.X + b.Rect.W - 1
		if got := strings.TrimSpace(string(line[end-len(want) : end])); got != want {
			t.Fatalf("%s should end with %q one column before the edge, got %q:\n%s", name, want, got, h.screen())
		}
	}
	if h.fgAt("6d") != styled.Foreground(h.a.th.Fg3) {
		t.Fatal("a row's time is in fg-3")
	}
	// The time of an idle row changes on its own, so the screen wakes for it.
	c.timers = nil
	h.a.sched.wakeAt = time.Time{}
	h.setSession("auth-refactor", func(v *protocol.SessionView) { v.State = protocol.StateIdle })
	h.setSession("api-tests", func(v *protocol.SessionView) { v.Since = c.now.Add(-59*time.Minute - 30*time.Second) })
	h.a.step(evUpdate{})
	c.run(31*time.Second, nil)
	h.see("1h")
}

func TestThePermissionCardIsAWaitBarWithTheFullCommand(t *testing.T) {
	h := start(t)
	h.openDemo()
	long := "curl -X POST https://example.com/api/v1/deploy -H 'content-type: application/json' -d '{\"service\":\"api\",\"version\":\"1.2.3\",\"region\":\"eu\"}' --fail-with-body"
	h.setSession("auth-refactor", func(v *protocol.SessionView) {
		v.State = protocol.StateWaiting
		v.Waiting = "permission"
		v.Permission = &protocol.Permission{ID: "p1", Tool: "Bash", Detail: long}
	})
	h.press(":b auth-refactor", "<CR>")
	w := h.a.ed.Cur
	if strings.ContainsAny(h.screen(), "╭╮╰╯") {
		t.Fatalf("the card is a bar, not a box:\n%s", h.screen())
	}
	tool := h.rowOf("┃ Bash")
	if tool < 0 {
		t.Fatalf("the card starts with its tool after a bar:\n%s", h.screen())
	}
	cells, sw, _ := h.s.GetContents()
	x := w.Rect.X
	if fg, _, _ := cells[tool*sw+x].Style.Decompose(); fg != styled.Foreground(h.a.th.Wait) {
		t.Fatal("the bar is in wait ink")
	}
	if _, _, attr := cells[tool*sw+x+2].Style.Decompose(); attr&tcell.AttrBold != 0 {
		t.Fatal("the tool is not bold: bold is for names with focus")
	}
	if fg, _, _ := cells[tool*sw+x+2].Style.Decompose(); fg != styled.Foreground(h.a.th.Fg2) {
		t.Fatal("the tool is in fg-2")
	}
	in := func(y int) string { return strings.TrimSpace(string([]rune(h.line(y))[x : x+w.Rect.W])) }
	var cmd string
	hint := 0
	for y := tool + 1; strings.HasPrefix(in(y), "┃"); y++ {
		if strings.Contains(in(y), "<Space>a allow") {
			hint = y
			continue
		}
		if fg, _, _ := cells[y*sw+x+2].Style.Decompose(); fg != styled.Foreground(h.a.th.Fg) {
			t.Fatalf("row %d of the command is not in fg", y)
		}
		cmd += strings.TrimPrefix(in(y), "┃")
	}
	if hint == 0 {
		t.Fatalf("the card ends with a hint of the keys:\n%s", h.screen())
	}
	if fg, _, _ := cells[hint*sw+x+2].Style.Decompose(); fg != styled.Foreground(h.a.th.Fg3) {
		t.Fatal("the hint is muted")
	}
	if strings.ReplaceAll(cmd, " ", "") != strings.ReplaceAll(long, " ", "") {
		t.Fatalf("the card should hold the full command, wrapped; got %q", cmd)
	}
}

func TestOpeningFromTheListTakesItsPlaceBesideTheChat(t *testing.T) {
	for _, keys := range [][]string{
		{":b api-tests", "<CR>"},
		{"<CR>"},
		{":open fresh", "<CR>", "<Esc>"},
	} {
		h := start(t)
		h.openDemo()
		h.press("<C-w>l")
		for keys[0] == "<CR>" && h.a.ed.Line(h.a.ed.Cur).Item != "api-tests" {
			h.press("j")
		}
		h.press(keys...)
		want := "api-tests"
		if keys[0] == ":open fresh" {
			want = "fresh"
		}
		wins := h.a.ed.Root.Windows()
		if len(wins) != 2 || wins[0].Buf.Session != "main" || wins[1] != h.a.ed.Cur {
			t.Fatalf("%q from the board should keep main beside it:\n%s", keys, h.screen())
		}
		if h.a.ed.Cur.Buf.Kind != buffers.KindChat || h.a.ed.Cur.Buf.Session != want {
			t.Fatalf("%q should open %s in the board's place, got %q", keys, want, h.a.ed.Cur.Buf.Session)
		}
	}
}

func TestEnterFromTheBoardOpensTheSessionInItsPlaceAndCtrlOBringsItBack(t *testing.T) {
	h := start(t)
	h.openDemo()
	mainWin := h.a.ed.Root.Windows()[0]
	h.press("<C-w>l", "gg", "j")
	pane := h.a.ed.Cur
	h.press("<CR>")
	wins := h.a.ed.Root.Windows()
	if len(wins) != 2 || wins[0] != mainWin || mainWin.Buf.Session != "main" || wins[1] != pane || h.a.ed.Cur != pane || pane.Buf.Session != "auth-refactor" {
		t.Fatalf("<CR> should open the session in the list's place, beside main; got %d windows:\n%s", len(wins), h.screen())
	}
	if d := mainWin.Rect.W - pane.Rect.W; d < -2 || d > 2 {
		t.Fatalf("main and the session should be half and half; widths %d %d", mainWin.Rect.W, pane.Rect.W)
	}
	h.press("<C-o>")
	if pane.Buf.Kind != buffers.KindSessions || h.a.ed.Cur != pane {
		t.Fatalf("<C-o> should bring the list back; got %q", pane.Buf.Name)
	}
	h.press("G", "<CR>")
	if len(h.a.ed.Root.Windows()) != 2 || pane.Buf.Session != "api-tests" || mainWin.Buf.Session != "main" {
		t.Fatalf("a second <CR> should open in the same place; got %d windows", len(h.a.ed.Root.Windows()))
	}
	h.press("<C-o>", ":b auth-refactor", "<CR>")
	if len(h.a.ed.Root.Windows()) != 2 || h.a.ed.Cur != pane || pane.Buf.Session != "auth-refactor" {
		t.Fatalf(":b from the list should follow <CR>; got %d windows", len(h.a.ed.Root.Windows()))
	}
}

// TestBackgroundWorkShowsAsItsOwnState: a turn that ended while its work runs
// on is neither running nor idle. Its glyph holds still, as only the
// running glyph moves.
func TestBackgroundWorkShowsAsItsOwnState(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b api-tests", "<CR>")
	h.setSession("api-tests", func(v *protocol.SessionView) {
		v.State = protocol.StateBackground
		v.Background = 2
		v.Since = time.Time{}
	})
	if h.rowOf("background · 1") < 0 || !strings.Contains(h.line(h.rowOf("◌ api-tests")), "2 in background") {
		t.Fatalf("the board should group the row under background and count its tasks:\n%s", h.screen())
	}
	w := h.a.ed.Cur
	if foot := w.Rect.Y + w.Rect.H - 1; !strings.Contains(h.inPane(w, foot), "◌ 2 in background") {
		t.Fatalf("the pane's status line should say what runs in the background:\n%s", h.screen())
	}
	before := h.screen()
	h.a.now = func() time.Time { return time.Now().Add(pulseEvery) }
	h.a.draw()
	if strings.Count(before, "◌") != strings.Count(h.screen(), "◌") {
		t.Fatal("the background glyph should not pulse")
	}
}
