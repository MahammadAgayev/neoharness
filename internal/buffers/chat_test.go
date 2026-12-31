package buffers

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func TestPatchOfSomeLines(t *testing.T) {
	f := parseDiff("diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n-c\n+B\n+C\n")[0]
	if f.Path != "x" || f.Added != 2 || f.Removed != 2 || len(f.Hunks) != 1 {
		t.Fatalf("%+v", f)
	}
	// Keep the first removal and the first addition.
	got := f.Patch(0, func(i int) bool { return i == 1 || i == 3 }, false)
	want := "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n c\n+B\n"
	if got != want {
		t.Fatalf("forward:\n%s", got)
	}
	got = f.Patch(0, func(i int) bool { return i == 1 || i == 3 }, true)
	want = "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n C\n"
	if got != want {
		t.Fatalf("reverse:\n%s", got)
	}
	if f.Patch(0, func(int) bool { return false }, false) != "" {
		t.Fatal("a patch with no change")
	}
}
func TestAPendingPermissionLineShowsItsCommandInFg(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventPermission, Tool: "Bash", Detail: "curl -X POST"})
	th := styled.NewTheme(256)
	for _, l := range b.Lines(80, th, 0) {
		for _, s := range l.Spans {
			if strings.Contains(s.Text, "curl") && s.Style != th.Fg {
				t.Fatal("you judge the command, so it is in fg")
			}
		}
	}
}

func TestALongMessageFromASessionFoldsToOneRow(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().turns = true
	brief := "Write health.go.\n\n- add GET /healthz\n- return 200 with the build\n- test it with go test\n\nTell me when gofmt and go vet pass."
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "main", Text: brief})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "main", Text: "and keep it short"})
	th := styled.NewTheme(256)
	text := func() string {
		var out []string
		for _, l := range b.Lines(80, th, 0) {
			pre := ""
			for _, p := range l.Prefix {
				pre += p.Text
			}
			out = append(out, strings.TrimSpace(pre+l.Text()))
		}
		return strings.Join(out, "\n")
	}
	got := text()
	if !strings.Contains(got, "▎ from main · brief ▸") || strings.Contains(got, "healthz") {
		t.Fatalf("a long brief should fold to one row:\n%s", got)
	}
	if !strings.Contains(got, "and keep it short") {
		t.Fatalf("a short message stays open:\n%s", got)
	}
	if !b.Toggle(0) {
		t.Fatal("za should open the brief")
	}
	if got := text(); !strings.Contains(got, "from main · brief ▾") || !strings.Contains(got, "add GET /healthz") {
		t.Fatalf("an open brief shows all of it:\n%s", got)
	}
}

func TestAnAnsweredPermissionHasNoGlyphSinceArtifactsUseTheDiamond(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventPermission, Tool: "Bash", Detail: "go test ./..."})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventAnswer, Text: "allow"})
	for _, l := range b.Lines(80, styled.NewTheme(256), 0) {
		if !strings.Contains(l.Text(), "go test") {
			continue
		}
		for _, s := range l.Prefix {
			if strings.Contains(s.Text, "◇") {
				t.Fatalf("the answered permission %q has ◇, the artifact glyph", l.Text())
			}
		}
		return
	}
	t.Fatal("the answered permission is not in the chat")
}

func TestOnlyTheNewestToolBlockSpins(t *testing.T) {
	b := NewChat("demo", "api")
	for _, e := range []protocol.Event{
		{Kind: protocol.EventTool, Tool: "Write", Detail: "a"},
		{Kind: protocol.EventPermission, Tool: "Write", Detail: "a"},
		{Kind: protocol.EventTool, Tool: "Read", Detail: "b"},
	} {
		b.Chat().AddEvent(e)
	}
	live := 0
	for _, bl := range b.Chat().blocks {
		if bl.live {
			live++
		}
	}
	if live != 1 || !b.Chat().last().live {
		t.Fatalf("%d live blocks; only the last should spin", live)
	}
}

func TestTurnEndStopsEverySpinner(t *testing.T) {
	b := NewChat("demo", "api")
	for _, e := range []protocol.Event{
		{Kind: protocol.EventTool, Tool: "mcp__neoharness__ask", Detail: "which release?"},
		{Kind: protocol.EventPermission, Tool: "Bash", Detail: "make release"},
		{Kind: protocol.EventTurnEnd},
	} {
		b.Chat().AddEvent(e)
	}
	if b.Live() {
		t.Fatal("a turn that ended still spins")
	}
}

func TestARunningToolKeepsItsCountWholeInANarrowPane(t *testing.T) {
	b := NewChat("demo", "api")
	for range 12 {
		b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "mcp__neoharness__report_progress", Detail: strings.Repeat("a long summary ", 8)})
	}
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventPermission, Tool: "mcp__neoharness__report_progress", Detail: strings.Repeat("a long summary ", 8)})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventAnswer, Text: "deny"})
	const w = 50
	lines := b.Lines(w, styled.NewTheme(256), 0)
	for _, want := range []string{"· 12 tool calls", "· deny"} {
		found := false
		for _, l := range lines {
			if strings.HasSuffix(l.Text(), want) {
				found = true
				if got := l.PrefixWidth() + styled.Width(l.Text()); got > w {
					t.Fatalf("%q is %d cells wide in a %d-cell pane", l.Text(), got, w)
				}
			}
		}
		if !found {
			t.Fatalf("no line ends with %q", want)
		}
	}
}

func TestQueuedMessagesShowAfterTheTranscript(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "first"})
	b.Chat().SetPending([]protocol.Event{{Kind: protocol.EventMessage, From: protocol.User, Text: "second"}})
	all := strings.Join(chatTexts(b.Lines(80, styled.NewTheme(256), 0)), "\n")
	if !strings.HasSuffix(all, "queued\nsecond") {
		t.Fatalf("a queued message should end the chat, marked queued:\n%s", all)
	}
	b.Chat().SetPending(nil)
	if all := strings.Join(chatTexts(b.Lines(80, styled.NewTheme(256), 0)), "\n"); strings.Contains(all, "queued") {
		t.Fatalf("a delivered message is no longer queued:\n%s", all)
	}
}

func TestYourMessagesShowAsTyped(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "run sum(i*i for i in range(3*10))\n\n# not a heading"})
	all := strings.Join(chatTexts(b.Lines(80, styled.NewTheme(256), 0)), "\n")
	if !strings.Contains(all, "sum(i*i for i in range(3*10))") || !strings.Contains(all, "# not a heading") {
		t.Fatalf("your message should show as typed:\n%s", all)
	}
}

func TestYourMessagesUseAnIrisBarWithoutATint(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: protocol.User, Text: "first line\nsecond line"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventText, Text: "the reply"})
	th := styled.NewTheme(256)
	for _, l := range b.Lines(80, th, 0) {
		text := strings.Join(chatTexts([]styled.Line{l}), "")
		if l.Tint {
			t.Errorf("row %q should have no tint", text)
		}
		if strings.Contains(text, "line") && (len(l.Prefix) == 0 || l.Prefix[0] != (styled.Span{Text: "▎ ", Style: th.Accent})) {
			t.Errorf("row %q: prefix %v, want the sent-message bar", text, l.Prefix)
		}
	}
}

// see when it ended and how long it ran, from the message that started it.
func TestATurnEndsWithItsTimeAndLength(t *testing.T) {
	today := time.Now()
	start := time.Date(today.Year(), today.Month(), today.Day(), 16, 32, 0, 0, time.Local)
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{At: start, Kind: protocol.EventMessage, From: protocol.User, Text: "go"})
	b.Chat().AddEvent(protocol.Event{At: start.Add(10 * time.Second), Kind: protocol.EventMessage, From: protocol.User, Text: "and this"})
	b.Chat().AddEvent(protocol.Event{At: start.Add(20 * time.Second), Kind: protocol.EventText, Text: "done"})
	b.Chat().AddEvent(protocol.Event{At: start.Add(105 * time.Second), Kind: protocol.EventTurnEnd})
	all := strings.Join(chatTexts(b.Lines(80, styled.NewTheme(256), 0)), "\n")
	want := "done " + start.Add(105*time.Second).Format("3:04 PM") + " · 1m 45s"
	if !strings.HasSuffix(strings.TrimSpace(all), want) {
		t.Fatalf("want the turn to end with %q:\n%s", want, all)
	}
}

func TestChatKeepsLineBreaks(t *testing.T) {
	b := NewChat("demo", "api")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventText, Text: "line 1\nline 2\n\npara"})
	all := strings.Join(chatTexts(b.Lines(80, styled.NewTheme(256), 0)), "\n")
	if !strings.Contains(all, "line 1\n") || strings.Contains(all, "line 1 line 2") {
		t.Fatalf("a chat should keep the agent's line breaks:\n%s", all)
	}
}

func TestLiveChatMatchesAFreshLayoutAtBothWidths(t *testing.T) {
	for _, turns := range []bool{false, true} {
		t.Run(fmt.Sprintf("turns=%t", turns), func(t *testing.T) {
			cached, fresh := NewChat("demo", "main"), NewChat("demo", "main")
			cached.Chat().turns, fresh.Chat().turns = turns, turns
			th := styled.NewTheme(256)
			compare := func() {
				t.Helper()
				for _, width := range []int{84, 42, 84} {
					for spin := range 2 {
						fresh.Chat().resetChatLayout()
						got, want := cached.Lines(width, th, spin), fresh.Lines(width, th, spin)
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("width %d, spin %d:\ngot  %q\nwant %q", width, spin, chatTexts(got), chatTexts(want))
						}
					}
				}
			}
			for _, ev := range []protocol.Event{
				{Kind: protocol.EventMessage, From: protocol.User, Text: "first request"},
				{Kind: protocol.EventMessage, From: "ops", Text: "extra context"},
				{Kind: protocol.EventTool, Tool: "Edit", Detail: "main.go", ID: "edit"},
				{Kind: protocol.EventText, Text: "first reply"},
				{Kind: protocol.EventTurnEnd},
				{Kind: protocol.EventMessage, From: protocol.User, Text: "second request"},
				{Kind: protocol.EventTool, Tool: "Read", ID: "read"},
				{Kind: protocol.EventPermission, Tool: "Read", Detail: "main.go"},
				{Kind: protocol.EventToolDone, ID: "edit", Added: 7},
				{Kind: protocol.EventAnswer, Text: "allowed"},
			} {
				for _, b := range []*Buffer{cached, fresh} {
					b.Chat().SetWorking(true)
					b.Chat().AddEvent(ev)
				}
				compare()
			}
			for _, b := range []*Buffer{cached, fresh} {
				b.Chat().SetStream("a live reply that wraps at different places in the two open splits")
				if !b.Toggle(2) {
					t.Fatal("could not open the old tool fold")
				}
			}
			compare()
			for _, b := range []*Buffer{cached, fresh} {
				b.Chat().AddEvent(protocol.Event{Kind: protocol.EventClear, Text: "cleared"})
				b.Chat().SetStream("")
				b.Chat().SetWorking(false)
			}
			compare()
		})
	}
}

func TestChronologicalChatFoldsSessionMessagesBelowTheLastTool(t *testing.T) {
	b := NewChat("demo", "main")
	for _, e := range []protocol.Event{
		{Kind: protocol.EventMessage, From: "lint", Text: "first peer message"},
		{Kind: protocol.EventMessage, From: protocol.User, Text: "my request"},
		{Kind: protocol.EventMessage, From: "tests", Text: "second peer message"},
		{Kind: protocol.EventTool, Tool: "Read", ID: "read"},
		{Kind: protocol.EventText, Text: "a finding"},
		{Kind: protocol.EventTool, Tool: "Edit", ID: "edit"},
		{Kind: protocol.EventText, Text: "the reply"},
		{Kind: protocol.EventTurnEnd},
		{Kind: protocol.EventMessage, From: "lint", Text: "another turn's message"},
		{Kind: protocol.EventText, Text: "a reply without tools"},
	} {
		b.Chat().AddEvent(e)
	}
	th := styled.NewTheme(256)
	visible := func() []styled.Line { return b.Lines(80, th, 0) }
	nonempty := func() []string {
		return slices.DeleteFunc(chatTexts(visible()), func(s string) bool { return s == "" })
	}
	want := []string{"my request", "1 tool call", "a finding", "1 tool call", "2 session messages", "the reply", "done", "a reply without tools", "1 session message"}
	if got := nonempty(); !slices.Equal(got, want) {
		t.Fatalf("closed chat = %q, want %q", got, want)
	}
	lines := visible()
	i := slices.Index(chatTexts(lines), "2 session messages")
	if !b.Toggle(lines[i].Block) {
		t.Fatal("could not open session messages")
	}
	want = slices.Insert(want, 5, "from lint", "first peer message", "from tests", "second peer message")
	if got := nonempty(); !slices.Equal(got, want) {
		t.Fatalf("open chat = %q, want %q", got, want)
	}
}

func TestChronologicalChatFoldsLiveMessagesAfterTheStreamWithoutTools(t *testing.T) {
	b := NewChat("demo", "main")
	b.Chat().SetWorking(true)
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "ops", Text: "a peer message"})
	th := styled.NewTheme(256)
	b.Lines(80, th, 0)
	b.Chat().SetStream("live reply")
	got := slices.DeleteFunc(chatTexts(b.Lines(80, th, 0)), func(s string) bool { return s == "" })
	if !slices.Equal(got, []string{"live reply", "1 session message"}) {
		t.Fatalf("live chat = %q", got)
	}
	b.Chat().SetStream("")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventNote, Text: "Interrupted."})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "ops", Text: "a new turn"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "read"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	b.Chat().SetWorking(false)
	got = slices.DeleteFunc(chatTexts(b.Lines(80, th, 0)), func(s string) bool { return s == "" })
	want := []string{"Interrupted.", "1 session message", "1 tool call", "1 session message", "done"}
	if !slices.Equal(got, want) {
		t.Fatalf("chat after interruption = %q, want %q", got, want)
	}
}

func TestTurnLayoutKeepsTheLiveFooterUnderTheStream(t *testing.T) {
	b := NewChat("demo", "main")
	b.Chat().turns = true
	b.Chat().SetWorking(true)
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "read"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Grep", Detail: "tool calls\nin tui/buffer.go", ID: "grep"})
	b.Chat().SetStream("streaming reply")
	th := styled.NewTheme(256)
	lines := b.Lines(80, th, 0)
	reply := slices.Index(chatTexts(lines), "streaming reply")
	footer := slices.IndexFunc(lines, func(l styled.Line) bool {
		return strings.Contains(l.Text(), "2 tool calls")
	})
	if reply < 0 || footer <= reply {
		t.Fatalf("live footer should follow streamed text: %q", chatTexts(lines))
	}
	if got := lines[footer].Prefix[0]; got != (styled.Span{Text: "  " + styled.Spinner[0] + " ", Style: th.Accent}) {
		t.Fatalf("want an Iris spinner before the tool count, got %v", got)
	}
	if got := lines[footer].Text(); got != "2 tool calls · Grep tool calls in tui/buffer.go" {
		t.Fatalf("want the count and latest tool after the spinner, got %q", got)
	}
	if narrow := chatTexts(b.Lines(30, th, 0)); !slices.Contains(narrow, "2 tool calls · Grep tool …") {
		t.Fatalf("want the tool preview to fit on one row, got %q", narrow)
	}
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventText, Text: "finished reply"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	b.Chat().SetWorking(false)
	settled := chatTexts(b.Lines(80, th, 0))
	if !slices.Contains(settled, "2 tool calls · done") {
		t.Fatalf("the footer should settle to done: %q", settled)
	}
}
func TestAFailedToolHasAnAlertUndercurlAndLinksADottedLine(t *testing.T) {
	th := styled.NewTheme(256)
	b := New("c", KindChat, &Chat{})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Bash", Detail: "go test ./...", ID: "t1"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, ID: "t1", Exit: 1, Text: "exit status 1"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	for i, bl := range b.Chat().blocks {
		if bl.kind == bTools {
			b.Toggle(i)
		}
	}
	found := false
	for _, l := range b.Lines(80, th, 0) {
		for _, sp := range l.Spans {
			if sp.Text == "  go test ./..." {
				found = true
				if sp.Style.GetUnderlineStyle() != tcell.UnderlineStyleCurly || sp.Style.GetUnderlineColor() != styled.Foreground(th.Alert) {
					t.Fatal("the failed call's command should have an alert undercurl")
				}
			}
		}
	}
	if !found {
		t.Fatal("the open fold should show the failed command")
	}
	if st := styled.LinkStyle(th, "https://x.dev"); st.GetUnderlineStyle() != tcell.UnderlineStyleDotted || st.GetUnderlineColor() != styled.Foreground(th.Run) {
		t.Fatal("a link has a dotted underline in run")
	}
}

func chatTexts(lines []styled.Line) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.Text())
	}
	return out
}
