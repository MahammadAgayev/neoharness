package tui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func TestLiveChatMatchesAFreshLayoutAtBothWidths(t *testing.T) {
	for _, turns := range []bool{false, true} {
		t.Run(fmt.Sprintf("turns=%t", turns), func(t *testing.T) {
			cached, fresh := newChat("demo", "main"), newChat("demo", "main")
			cached.Chat().turns, fresh.Chat().turns = turns, turns
			th := styled.NewTheme(256)
			compare := func() {
				t.Helper()
				for _, width := range []int{84, 42, 84} {
					for spin := range 2 {
						fresh.Chat().resetChatLayout()
						got, want := cached.Lines(width, th, spin), fresh.Lines(width, th, spin)
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("width %d, spin %d:\ngot  %q\nwant %q", width, spin, texts(got), texts(want))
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
	b := newChat("demo", "main")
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
		return slices.DeleteFunc(texts(visible()), func(s string) bool { return s == "" })
	}
	want := []string{"my request", "1 tool call", "a finding", "1 tool call", "2 session messages", "the reply", "done", "a reply without tools", "1 session message"}
	if got := nonempty(); !slices.Equal(got, want) {
		t.Fatalf("closed chat = %q, want %q", got, want)
	}
	lines := visible()
	i := slices.Index(texts(lines), "2 session messages")
	if !b.Toggle(lines[i].Block) {
		t.Fatal("could not open session messages")
	}
	want = slices.Insert(want, 5, "from lint", "first peer message", "from tests", "second peer message")
	if got := nonempty(); !slices.Equal(got, want) {
		t.Fatalf("open chat = %q, want %q", got, want)
	}
}

func TestChronologicalChatFoldsLiveMessagesAfterTheStreamWithoutTools(t *testing.T) {
	b := newChat("demo", "main")
	b.Chat().SetWorking(true)
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "ops", Text: "a peer message"})
	th := styled.NewTheme(256)
	b.Lines(80, th, 0)
	b.Chat().SetStream("live reply")
	got := slices.DeleteFunc(texts(b.Lines(80, th, 0)), func(s string) bool { return s == "" })
	if !slices.Equal(got, []string{"live reply", "1 session message"}) {
		t.Fatalf("live chat = %q", got)
	}
	b.Chat().SetStream("")
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventNote, Text: "Interrupted."})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventMessage, From: "ops", Text: "a new turn"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "read"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	b.Chat().SetWorking(false)
	got = slices.DeleteFunc(texts(b.Lines(80, th, 0)), func(s string) bool { return s == "" })
	want := []string{"Interrupted.", "1 session message", "1 tool call", "1 session message", "done"}
	if !slices.Equal(got, want) {
		t.Fatalf("chat after interruption = %q, want %q", got, want)
	}
}

func TestTurnLayoutCombinesToolGroupsUnderTheReply(t *testing.T) {
	h := start(t)
	h.openDemo()
	b := h.a.chat("layout-test")
	at := time.Now().Add(-8 * time.Second)
	for _, e := range []protocol.Event{
		{Kind: protocol.EventMessage, From: protocol.User, Text: "the request", At: at},
		{Kind: protocol.EventTool, Tool: "Read", Detail: "main.go", ID: "read"},
		{Kind: protocol.EventText, Text: "one finding"},
		{Kind: protocol.EventTool, Tool: "Edit", Detail: "main.go", ID: "edit"},
		{Kind: protocol.EventText, Text: "the reply"},
		{Kind: protocol.EventTurnEnd, At: at.Add(8 * time.Second)},
	} {
		b.Chat().AddEvent(e)
	}
	b.Chat().SetWorking(false)
	render := func() string { return strings.Join(texts(b.Lines(100, h.a.th, 0)), "\n") }
	h.a.useInit(`neoharness.o.chat_layout = "chronological"`)
	if text := render(); strings.Index(text, "1 tool call") < 0 || strings.Index(text, "1 tool call") > strings.Index(text, "one finding") {
		t.Fatalf("the chronological layout should show tools in order:\n%s", text)
	}
	h.a.useInit("") // "turns" is the default
	lines := b.Lines(100, h.a.th, 0)
	footer := slices.IndexFunc(texts(lines), func(s string) bool { return strings.Contains(s, "2 tool calls · done") })
	reply := slices.Index(texts(lines), "the reply")
	if reply < 0 || footer <= reply || strings.Count(render(), "tool call") != 1 {
		t.Fatalf("one tool fold should follow the reply:\n%s", render())
	}
	if !b.Toggle(lines[footer].Block) {
		t.Fatal("the footer should open with the existing fold operation")
	}
	var ids []string
	for _, l := range b.Lines(100, h.a.th, 0) {
		if id, ok := strings.CutPrefix(l.Item, toolRow); ok {
			ids = append(ids, id)
		}
	}
	if !slices.Equal(ids, []string{"read", "edit"}) {
		t.Fatalf("tool rows = %q, want both tools in call order", ids)
	}
}

func TestTurnLayoutKeepsTheLiveFooterUnderTheStream(t *testing.T) {
	b := newChat("demo", "main")
	b.Chat().turns = true
	b.Chat().SetWorking(true)
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Read", ID: "read"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTool, Tool: "Grep", Detail: "tool calls\nin tui/buffer.go", ID: "grep"})
	b.Chat().SetStream("streaming reply")
	th := styled.NewTheme(256)
	lines := b.Lines(80, th, 0)
	reply := slices.Index(texts(lines), "streaming reply")
	footer := slices.IndexFunc(lines, func(l styled.Line) bool {
		return strings.Contains(l.Text(), "2 tool calls")
	})
	if reply < 0 || footer <= reply {
		t.Fatalf("live footer should follow streamed text: %q", texts(lines))
	}
	if got := lines[footer].Prefix[0]; got != (styled.Span{Text: "  " + styled.Spinner[0] + " ", Style: th.Accent}) {
		t.Fatalf("want an Iris spinner before the tool count, got %v", got)
	}
	if got := lines[footer].Text(); got != "2 tool calls · Grep tool calls in tui/buffer.go" {
		t.Fatalf("want the count and latest tool after the spinner, got %q", got)
	}
	if narrow := texts(b.Lines(30, th, 0)); !slices.Contains(narrow, "2 tool calls · Grep tool …") {
		t.Fatalf("want the tool preview to fit on one row, got %q", narrow)
	}
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventText, Text: "finished reply"})
	b.Chat().AddEvent(protocol.Event{Kind: protocol.EventTurnEnd})
	b.Chat().SetWorking(false)
	settled := texts(b.Lines(80, th, 0))
	if !slices.Contains(settled, "2 tool calls · done") {
		t.Fatalf("the footer should settle to done: %q", settled)
	}
}
