package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// rowOf is the screen row a text first shows on; -1 when it does not.
func (h *neoharness) rowOf(want string) int {
	for i, line := range strings.Split(h.screen(), "\n") {
		if strings.Contains(line, want) {
			return i
		}
	}
	return -1
}

func (h *neoharness) line(y int) string { return strings.Split(h.screen(), "\n")[y] }

func TestPromptMarksOnlyTheFirstVisibleDraftRow(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o", "i")
	for i := 1; i <= maxPromptLines+2; i++ {
		h.press("draft line "+strconv.Itoa(i), "<C-j>")
	}
	h.a.draw()
	first := h.rowOf("▎ draft line 4")
	if first < 0 || h.fgAt("▎ draft line 4") != styled.Foreground(h.a.th.Accent) {
		t.Fatalf("the first visible row should have the accent marker:\n%s", h.screen())
	}
	x := h.a.ed.Cur.Rect.X
	for i := 5; i <= maxPromptLines+2; i++ {
		if got := h.line(first + i - 4)[x:]; !strings.HasPrefix(got, "  draft line "+strconv.Itoa(i)) {
			t.Fatalf("continuation %d is not aligned without a marker: %q", i, got)
		}
	}
}

func TestEachPaneHasAStatusLineAtItsFootAndFocusShowsInIt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press(":b auth-refactor", "<CR>", "<C-w>v", ":b main", "<CR>")
	// left has focus, right does not.
	left := h.a.ed.Cur
	right := h.a.windowOf("auth-refactor")
	if left == right || right == nil {
		t.Fatal("two chats should show")
	}
	if top := strings.TrimSpace(h.line(0)); top != "" {
		t.Fatalf("no bar on top: the top row is blank:\n%s", h.screen())
	}
	foot := left.Rect.Y + left.Rect.H - 1
	if !strings.Contains(h.inPane(left, foot), "main") || !strings.Contains(h.inPane(right, foot), "auth-refactor") || !strings.Contains(h.inPane(right, foot), "running") {
		t.Fatalf("each pane's last row names it and its state:\n%s", h.screen())
	}
	cells, w, _ := h.s.GetContents()
	name := func(win *editor.Window) tcell.Style { return cells[foot*w+win.Rect.X+1].Style }
	if styled.Foreground(name(left)) != styled.Foreground(h.a.th.Fg) || !boldOf(name(left)) {
		t.Fatal("the focused pane's name should be in bold fg")
	}
	if styled.Foreground(name(right)) != styled.Foreground(h.a.th.Fg2) || boldOf(name(right)) {
		t.Fatal("a pane without focus should have its name in fg-2")
	}
	h.a.ed.Cur = right
	h.a.draw()
	cells, _, _ = h.s.GetContents()
	if !boldOf(name(right)) || boldOf(name(left)) {
		t.Fatal("the bold name should move with the focus")
	}
}

func TestTheCommandLineIsTheLastRowAndNamesTheWorkspaceOnce(t *testing.T) {
	h := start(t)
	h.openDemo()
	v := h.a.srv.sessions["main"]
	v.Model, v.Context, v.ContextWindow = "claude-opus-5", 100, 1000
	v.Widgets = fullStatus(v)
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	w := h.a.ed.Cur
	if foot := h.inPane(w, w.Rect.Y+w.Rect.H-1); !strings.Contains(foot, "opus-5 · ctx 10%") {
		t.Fatalf("a chat's status line shows its model and context:\n%s", foot)
	}
	h.press("<C-w>v")
	_, H := h.s.Size()
	if n := strings.Count(h.screen(), "demo"); n != 1 {
		t.Fatalf("the workspace should show once, got %d:\n%s", n, h.screen())
	}
	last := h.line(H - 1)
	for _, want := range []string{"demo", "● 1 running"} {
		if !strings.Contains(last, want) {
			t.Fatalf("the command line should show %q on its right:\n%s", want, last)
		}
	}
	h.press(":")
	if !strings.HasPrefix(strings.TrimSpace(h.line(H-1)), ":") {
		t.Fatal("the command line should be the last row")
	}
}

// inPane is a row of the screen within a window's columns.
func (h *neoharness) inPane(w *editor.Window, y int) string {
	return strings.TrimSpace(string([]rune(h.line(y))[w.Rect.X : w.Rect.X+w.Rect.W]))
}

func TestThePromptHasOneBlankRowAboveAndBelow(t *testing.T) {
	h := start(t)
	h.openDemo()
	_, H := h.s.Size()
	w := h.a.ed.Cur
	applyAll(h, protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "sent message"})
	prompt := h.rowOf("▎ write to main")
	messageX, _ := h.at("▎ sent message")
	promptX, _ := h.at("▎ write to main")
	if messageX != promptX {
		t.Fatalf("prompt marker at column %d, want sent message column %d", promptX, messageX)
	}
	if got := h.fgAt("▎ write to main"); got != styled.Foreground(h.a.th.Fg3) {
		t.Fatalf("idle prompt marker = %v, want muted", got)
	}
	if prompt != H-4 || h.inPane(w, H-3) != "" || !strings.HasPrefix(h.inPane(w, H-2), "main") {
		t.Fatalf("one blank row parts the prompt from the status line; prompt row %d:\n%s", prompt, h.screen())
	}
	promptBg := func(y int) tcell.Color {
		cells, width, _ := h.s.GetContents()
		_, bg, _ := cells[y*width+w.Rect.X].Style.Decompose()
		return bg
	}
	_, base, _ := h.a.th.Base.Decompose()
	if got := promptBg(prompt); got != base {
		t.Fatalf("inactive prompt background = %v, want %v", got, base)
	}
	h.press("i")
	for i := 0; i < 40; i++ {
		e := protocol.Event{Kind: protocol.EventText, Text: "line"}
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main", Event: &e})
	}
	h.a.draw()
	if h.inPane(w, H-5) != "" || h.inPane(w, H-6) == "" {
		t.Fatalf("one blank row, not two, parts the stream from the prompt:\n%s", h.screen())
	}
	_, want, _ := h.a.th.CursorLine.Decompose()
	if got := promptBg(prompt); got != want {
		t.Fatalf("active prompt background = %v, want %v", got, want)
	}
	for _, y := range []int{prompt - 1, prompt + 1} {
		if got := promptBg(y); got != base {
			t.Fatalf("padding row %d has background %v, want %v", y, got, base)
		}
	}
}

func TestThePromptDockIsRecapThenTodoThenPrompt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<Esc>")
	v := h.a.srv.sessions["main"]
	v.Widgets = []protocol.Widget{recapWidget("Cache added; review next."), todoWidget}
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.a.draw()
	recap, todo, prompt := h.rowOf("※ recap: Cache added"), h.rowOf("0 of 2 · Write its test"), h.rowOf("▎ write to")
	if recap < 0 || todo != recap+2 || prompt != todo+2 {
		t.Fatalf("the recap, task line, and prompt should have blank rows between them; rows %d %d %d:\n%s", recap, todo, prompt, h.screen())
	}
	if w := h.a.ed.Cur; h.inPane(w, recap-1) != "" || h.inPane(w, recap+1) != "" || h.inPane(w, prompt+1) != "" {
		t.Fatalf("blank rows should surround the recap and follow the prompt:\n%s", h.screen())
	}
	if strings.Contains(h.screen(), "╭") || strings.Contains(h.screen(), "▍") || strings.Contains(h.screen(), "×") {
		t.Fatalf("the recap is dim text, with no box, bar or ×:\n%s", h.screen())
	}
	if fg := h.fgAt("Cache added"); fg != styled.Foreground(h.a.th.Fg3) {
		t.Fatal("the recap should be dim, in fg-3")
	}

}

func TestEveryPaneHasTheSameInsetFromItsSeparator(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>v")
	cells, w, _ := h.s.GetContents()
	for _, win := range h.a.ed.Root.Windows()[1:] {
		x := win.Rect.X
		if sep := string(cells[2*w+x-2].Runes); sep != "│" {
			t.Fatalf("a pane should start two columns after its separator, found %q", sep)
		}
		if gap := string(cells[2*w+x-1].Runes); gap != " " && gap != "" {
			t.Fatalf("the column after a separator should be blank, found %q", gap)
		}
	}
}

func boldOf(st tcell.Style) bool {
	_, _, attr := st.Decompose()
	return attr&tcell.AttrBold != 0
}

func bgOf(st tcell.Style) tcell.Color {
	_, bg, _ := st.Decompose()
	return bg
}

// The status line is a bar at each pane's foot, as Vim's StatusLine and
// StatusLineNC, so every pane, the first session's too, shows where it ends.
// The focused one has its colors: branch, model and context.
func TestTheStatusLineIsABarWithColorsInTheFocusedPane(t *testing.T) {
	h := start(t)
	h.openDemo()
	v := h.a.srv.sessions["main"]
	v.Branch, v.Model, v.Context, v.ContextWindow = "trunk", "claude-opus-5", 100, 1000
	v.Widgets = fullStatus(v)
	h.a.apply(protocol.Update{Kind: protocol.UpdateSession, Workspace: "demo", Session: v.Name, View: &v})
	h.press("<Esc>")
	mainWin, board := h.a.ed.Cur, h.board()
	cells, sw, _ := h.s.GetContents()
	at := func(w *editor.Window, x int) tcell.Style { return cells[(w.Rect.Y+w.Rect.H-1)*sw+x].Style }
	for x := mainWin.Rect.X; x < mainWin.Rect.X+mainWin.Rect.W; x++ {
		if bgOf(at(mainWin, x)) != bgOf(h.a.th.StatusLine) {
			t.Fatalf("the focused pane's status line should be a StatusLine bar, col %d", x)
		}
	}
	if bgOf(at(board, board.Rect.X)) != bgOf(h.a.th.StatusLineNC) || bgOf(h.a.th.StatusLineNC) == bgOf(h.a.th.StatusLine) {
		t.Fatal("a pane without focus should have a StatusLineNC bar")
	}
	for text, want := range map[string]tcell.Style{"trunk": h.a.th.Run, "opus-5": h.a.th.Peer, "ctx 10%": h.a.th.Done} {
		if fg := h.fgAt(text); fg != styled.Foreground(want) {
			t.Errorf("%q should have its color in the focused pane", text)
		}
	}
	if fg := styled.Foreground(at(board, board.Rect.X+1)); fg != styled.Foreground(h.a.th.Fg2) {
		t.Fatal("a pane without focus should have its name in fg-2")
	}
	h.press("<C-w>l")
	if fg := h.fgAt("ctx 10%"); fg != styled.Foreground(h.a.th.Fg3) {
		t.Fatal("a pane without focus should have its meta in fg-3")
	}
}

// TestAResizeKeepsTheChatCursorOnItsText: the rows wrap again at another
// width, so the same row number is other text; the cursor stays on its own.
func TestAResizeKeepsTheChatCursorOnItsText(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<C-w>o")
	h.s.SetSize(160, 40)
	long := strings.Repeat("a reply that wraps more when the window is narrow ", 6)
	applyAll(h, protocol.Event{Kind: protocol.EventText, Text: long}, protocol.Event{Kind: protocol.EventText, Text: "the end"})
	h.press("G", "k", "k")
	before := h.a.ed.Line(h.a.ed.Cur)
	h.s.SetSize(50, 40)
	h.a.draw()
	if got := h.a.ed.Line(h.a.ed.Cur); got.Block != before.Block {
		t.Fatalf("cursor went from block %d (%q) to block %d (%q)", before.Block, before.Text(), got.Block, got.Text())
	}
	if !strings.Contains(h.screen(), before.Text()[:min(len(before.Text()), 8)]) {
		t.Fatalf("the cursor's text is not on screen:\n%s", h.screen())
	}
}
