package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func TestLAndHMoveOverAWideCharacterAtOnce(t *testing.T) {
	h := editDemo(t, "日本 ab\n")
	h.press("0")
	col := h.a.ed.Cur.Col
	var cols []int
	for _, k := range []string{"l", "l", "l", "h", "h"} {
		h.press(k)
		cols = append(cols, h.a.ed.Cur.Col-col)
	}
	if want := []int{2, 4, 5, 4, 2}; !slices.Equal(cols, want) {
		t.Fatalf("l l l h h moved the cursor to columns %v after the first, want %v", cols, want)
	}
}

func TestAnOperatorThatTakesNothingKeepsTheRegister(t *testing.T) {
	h, ed := srcEdit(t, "alpha beta")
	h.press("yiw", "y0", "d0")
	if got := h.a.ed.Reg.Text; got != "alpha" || ed.Text() != "# D\n\nalpha beta\n" {
		t.Fatalf("y0 and d0 at the start took nothing, but the register is %q and the text %q", got, ed.Text())
	}
}

func TestYankInsideBracketsOverLinesMovesToItsStart(t *testing.T) {
	h := editDemo(t, "f { a\n  b }\n")
	h.press(":e", "<CR>", "/a", "<CR>")
	ed := h.a.ed.Cur.Buf.Edit()
	h.press("yi{")
	if got := h.a.ed.Reg.Text; got != " a\n  b " || ed.Line != 0 || ed.Off != 3 {
		t.Fatalf("yi{ took %q and left the cursor at %d:%d, want 0:3, the start of it", got, ed.Line, ed.Off)
	}
}

func TestWhatAnOperatorTakes(t *testing.T) {
	e := buffers.NewEditor("", "foo (a, [b]) bar\n  {\n    x\n  }\n\nlast")
	for _, c := range []struct {
		at    buffers.Pos
		op    byte
		m     string
		n     int
		want  buffers.Stretch
		found bool
	}{
		{buffers.Pos{Line: 0, Off: 0}, 'd', "w", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 0, Off: 4}}, true},
		{buffers.Pos{Line: 0, Off: 0}, 'c', "w", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 0, Off: 3}}, true},
		{buffers.Pos{Line: 0, Off: 0}, 'd', "e", 2, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 0, Off: 5}}, true},
		{buffers.Pos{Line: 0, Off: 6}, 'd', "b", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 5}, To: buffers.Pos{Line: 0, Off: 6}}, true},
		{buffers.Pos{Line: 0, Off: 4}, 'y', "%", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 4}, To: buffers.Pos{Line: 0, Off: 12}}, true},
		{buffers.Pos{Line: 0, Off: 8}, 'd', "i(", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 5}, To: buffers.Pos{Line: 0, Off: 11}}, true},
		{buffers.Pos{Line: 0, Off: 8}, 'd', "a[", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 8}, To: buffers.Pos{Line: 0, Off: 11}}, true},
		{buffers.Pos{Line: 0, Off: 0}, 'd', "tb", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 0, Off: 9}}, true},
		{buffers.Pos{Line: 0, Off: 0}, 'd', "i)", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 0, Off: 0}}, false},
		{buffers.Pos{Line: 2, Off: 4}, 'd', "i{", 1, buffers.Stretch{From: buffers.Pos{Line: 2, Off: 0}, To: buffers.Pos{Line: 2, Off: 0}, Lines: true}, true},
		{buffers.Pos{Line: 2, Off: 4}, 'd', "a{", 1, buffers.Stretch{From: buffers.Pos{Line: 1, Off: 2}, To: buffers.Pos{Line: 3, Off: 3}}, true},
		{buffers.Pos{Line: 1, Off: 0}, 'y', "j", 2, buffers.Stretch{From: buffers.Pos{Line: 1, Off: 0}, To: buffers.Pos{Line: 3, Off: 0}, Lines: true}, true},
		{buffers.Pos{Line: 5, Off: 0}, 'y', "j", 1, buffers.Stretch{}, false},
		{buffers.Pos{Line: 2, Off: 0}, 'd', "d", 1, buffers.Stretch{From: buffers.Pos{Line: 2, Off: 0}, To: buffers.Pos{Line: 2, Off: 0}, Lines: true}, true},
		{buffers.Pos{Line: 1, Off: 0}, 'd', "ap", 1, buffers.Stretch{From: buffers.Pos{Line: 0, Off: 0}, To: buffers.Pos{Line: 4, Off: 0}, Lines: true}, true},
	} {
		e.Line, e.Off = c.at.Line, c.at.Off
		got, ok := e.Target(c.op, c.m, c.n)
		if ok != c.found || ok && got != c.want {
			t.Errorf("%c%s at %v: got %+v %v, want %+v %v", c.op, c.m, c.at, got, ok, c.want, c.found)
		}
	}
}

func TestBlockYankInTheChatSelectsByColumn(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main",
		Event: &protocol.Event{Kind: protocol.EventText, Text: "日本語abc\n\nxyzwabc\n"}})
	h.a.draw()
	w := h.a.ed.Cur
	w.Cur, w.Col = 4, 2
	h.press("<C-v>", "2j")
	w.Col = 5
	h.press("y")
	// A wide character is two columns: the block is columns 2 to 5 of each row.
	if got := h.a.ed.Reg.Text; got != "日本\n\nxyzw" {
		t.Fatalf("<C-v> 2j y over columns 2 to 5 yanked %q", got)
	}
}

func TestAYankInTheChatTakesItsCount(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("gg", "2yy")
	if got := h.a.ed.Reg.Text; got != "split the session store out\n" || !h.a.ed.Reg.Lines {
		t.Fatalf("2yy yanked %q", got)
	}
}

func TestAYankInTheChatJoinsWrappedRows(t *testing.T) {
	h := start(t)
	h.openDemo()
	prose := strings.TrimSpace(strings.Repeat("words that wrap at the width of the window ", 8))
	path := strings.Repeat("a/long/path/", 20)
	for _, c := range []struct{ from, text, want string }{
		{"", prose, prose},
		{"", path, path},
		{"", prose + "\nnext", prose + "\nnext"},
		{protocol.User, "if x:\n    " + prose + "\n    y", "if x:\n    " + prose + "\n    y"},
	} {
		kind := protocol.EventText
		if c.from != "" {
			kind = protocol.EventMessage
		}
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main",
			Event: &protocol.Event{Kind: kind, From: c.from, Text: c.text}})
		h.a.draw()
		h.press("gg", "0", "v")
		h.a.ed.GoEnd(h.a.ed.Cur, 0)
		h.a.ed.Cur.Col = rowEnd
		h.a.ed.ClampCol(h.a.ed.Cur)
		h.press("y")
		if got := h.a.ed.Reg.Text; !strings.HasSuffix(got, "\n"+c.want) {
			t.Errorf("v y took\n%q, want the end\n%q", got, c.want)
		}
		h.press("gg", "V")
		h.a.ed.GoEnd(h.a.ed.Cur, 0)
		h.press("y")
		if got := h.a.ed.Reg.Text; !strings.HasSuffix(strings.TrimSuffix(got, "\n"), "\n"+c.want) {
			t.Errorf("V y took\n%q, want the end\n%q", got, c.want)
		}
	}
}

func TestLeaderYInThePromptYanksThePromptLine(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "one", "<S-CR>", "two", "<Esc>", "<Space>y")
	if got := h.a.ed.Reg.Text; got != "two" || !h.a.ed.Reg.Lines {
		t.Fatalf("<leader>y in the prompt yanked %q", got)
	}
}

func TestTheCursorInASourceLineCountsCellsNotRunes(t *testing.T) {
	h, ed := srcEdit(t, "e\u0301x end")
	h.press("$", "x")
	if got := ed.Text(); got != "# D\n\ne\u0301x en\n" {
		t.Fatalf("$ x on a line with a combining mark = %q, want the last rune gone", got)
	}
}

func TestAnInsertThatTypesNothingIsNoUndoStep(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "abc", "<Esc>", "i", "<Esc>", "u")
	if h.prompt() != "" {
		t.Fatalf("u after i<Esc> should take back the typing: prompt %q", h.prompt())
	}

	h, ed := srcEdit(t, "alpha")
	h.press("A", "!", "<Esc>", "i", "<Esc>", "a", "<Esc>", "u")
	if got := ed.Text(); got != "# D\n\nalpha\n" {
		t.Fatalf("u after i<Esc> should take back the typing: %q", got)
	}
}

func TestDotRepeatsTextTypedInThePrompt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "one two", "<Esc>", "0", "A", "!", "<Esc>", "b", ".")
	if got := h.prompt(); got != "one two!!" {
		t.Fatalf("A ! <Esc> . = %q", got)
	}
	h.press("0", "i", ">", "<Esc>", "w", "w", ".")
	if got := h.prompt(); got != ">one >two!!" {
		t.Fatalf("i > <Esc> w w . = %q", got)
	}
}

func TestCtrlWInThePromptStopsAtTheStartOfItsLine(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "one", "<S-CR>", "  ", "<C-w>")
	if got := h.prompt(); got != "one\n" {
		t.Fatalf("<C-w> after blanks took %q, want only the blanks", got)
	}
	h.press("<C-w>")
	if got := h.prompt(); got != "" {
		t.Fatalf("<C-w> at the start of a line should take the line break and the word before it, left %q", got)
	}
}

func TestMotionsGoOverTheRowsOfAChat(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "main",
		Event: &protocol.Event{Kind: protocol.EventText, Text: "alpha beta\ngamma\n\ndelta a.b end\n"}})
	h.press("<Esc>", "/alpha", "<CR>")
	w := h.a.ed.Cur
	top := w.Cur
	at := func(want int, text string) {
		t.Helper()
		if got := string([]rune(h.a.ed.Line(w).Text())[w.Col-h.a.ed.Line(w).PrefixWidth():]); w.Cur-top != want || got != text {
			t.Errorf("row %d at %q, want row %d at %q", w.Cur-top, got, want, text)
		}
	}
	h.press("2w")
	at(1, "gamma")
	h.press("b")
	at(0, "beta")
	h.press("}")
	if w.Cur-top != 2 {
		t.Errorf("} went to row %d, want the empty row 2", w.Cur-top)
	}
	h.press("w", "W")
	at(3, "a.b end")
	h.press("E")
	at(3, "b end")
	h.press("yB")
	if h.a.ed.Reg.Text != "a." {
		t.Errorf("yB took %q", h.a.ed.Reg.Text)
	}
}

func TestDollarOnALineOfSpacesGoesToItsEnd(t *testing.T) {
	h := editDemo(t, "ab\n    \nc\n")
	h.press("gg", "j", "$", "i", "Z", "<Esc>")
	if got := h.a.ed.Cur.Buf.Edit().Text(); got != "ab\n   Z \nc\n" {
		t.Fatalf("$ i Z = %q", got)
	}
}

func TestDeleteReachesTheEmptyLastLineOfThePrompt(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("i", "one", "<C-j>", "<Esc>", "k", "dj")
	if h.prompt() != "" {
		t.Fatalf("dj left %q in the prompt", h.prompt())
	}
}

func TestRepeatInVisualDoesNothing(t *testing.T) {
	for _, keys := range [][]string{
		{"i", "It is ok. Go", "<Esc>", "v", ".", "<Esc>"},
		{"v", "J", ".", "<Esc>", "."},
	} {
		h, _ := srcEdit(t, "alpha beta\ngamma\ndelta\nend")
		h.press(keys...)
	}
}

func TestPasteOnALineOfNoWidth(t *testing.T) {
	e := buffers.NewEditor("", "\u200b")
	e.Reg = &buffers.Register{Text: "x"}
	e.Off = 1
	e.Put(true)
	if e.Text() != "\u200bx" {
		t.Fatalf("p = %q", e.Text())
	}
}
