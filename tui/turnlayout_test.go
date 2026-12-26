package tui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestLiveChatMatchesAFreshLayoutAtBothWidths(t *testing.T) {
	for _, turns := range []bool{false, true} {
		t.Run(fmt.Sprintf("turns=%t", turns), func(t *testing.T) {
			cached, fresh := newChat("demo", "main"), newChat("demo", "main")
			cached.turns, fresh.turns = turns, turns
			th := newTheme(256)
			compare := func() {
				t.Helper()
				for _, width := range []int{84, 42, 84} {
					for spin := range 2 {
						fresh.resetChatLayout()
						got, want := cached.Lines(width, th, spin), fresh.Lines(width, th, spin)
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("width %d, spin %d:\ngot  %q\nwant %q", width, spin, texts(got), texts(want))
						}
					}
				}
			}
			for _, ev := range []model.Event{
				{Kind: model.EventMessage, From: model.User, Text: "first request"},
				{Kind: model.EventTool, Tool: "Edit", Detail: "main.go", ID: "edit"},
				{Kind: model.EventText, Text: "first reply"},
				{Kind: model.EventTurnEnd},
				{Kind: model.EventMessage, From: model.User, Text: "second request"},
				{Kind: model.EventTool, Tool: "Read", ID: "read"},
				{Kind: model.EventPermission, Tool: "Read", Detail: "main.go"},
				{Kind: model.EventToolDone, ID: "edit", Added: 7},
				{Kind: model.EventAnswer, Text: "allowed"},
			} {
				for _, b := range []*Buffer{cached, fresh} {
					b.SetWorking(true)
					b.AddEvent(ev)
				}
				compare()
			}
			for _, b := range []*Buffer{cached, fresh} {
				b.SetStream("a live reply that wraps at different places in the two open splits")
				if !b.Toggle(1) {
					t.Fatal("could not open the old tool fold")
				}
			}
			compare()
			for _, b := range []*Buffer{cached, fresh} {
				b.AddEvent(model.Event{Kind: model.EventClear, Text: "cleared"})
				b.SetStream("")
				b.SetWorking(false)
			}
			compare()
		})
	}
}

func TestTurnLayoutCombinesToolGroupsUnderTheReply(t *testing.T) {
	h := start(t)
	h.openDemo()
	b := h.a.chat("layout-test")
	at := time.Now().Add(-8 * time.Second)
	for _, e := range []model.Event{
		{Kind: model.EventMessage, From: model.User, Text: "the request", At: at},
		{Kind: model.EventTool, Tool: "Read", Detail: "main.go", ID: "read"},
		{Kind: model.EventText, Text: "one finding"},
		{Kind: model.EventTool, Tool: "Edit", Detail: "main.go", ID: "edit"},
		{Kind: model.EventText, Text: "the reply"},
		{Kind: model.EventTurnEnd, At: at.Add(8 * time.Second)},
	} {
		b.AddEvent(e)
	}
	b.SetWorking(false)
	render := func() string { return strings.Join(texts(b.Lines(100, h.a.th, 0)), "\n") }
	if text := render(); strings.Index(text, "1 tool call") < 0 || strings.Index(text, "1 tool call") > strings.Index(text, "one finding") {
		t.Fatalf("default layout should still show tools in order:\n%s", text)
	}
	h.a.runConfig(`neoharness.o.chat_layout = "turns"`, "init.lua", false)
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
	b.turns = true
	b.SetWorking(true)
	b.AddEvent(model.Event{Kind: model.EventTool, Tool: "Read", ID: "read"})
	b.AddEvent(model.Event{Kind: model.EventTool, Tool: "Grep", Detail: "tool calls\nin tui/buffer.go", ID: "grep"})
	b.SetStream("streaming reply")
	th := newTheme(256)
	lines := b.Lines(80, th, 0)
	reply := slices.Index(texts(lines), "streaming reply")
	footer := slices.IndexFunc(lines, func(l Line) bool {
		return strings.Contains(l.Text(), "2 tool calls")
	})
	if reply < 0 || footer <= reply {
		t.Fatalf("live footer should follow streamed text: %q", texts(lines))
	}
	if got := lines[footer].Prefix[0]; got != (Span{"  " + spinner[0] + " ", th.Accent}) {
		t.Fatalf("want an Iris spinner before the tool count, got %v", got)
	}
	if got := lines[footer].Text(); got != "2 tool calls · Grep tool calls in tui/buffer.go" {
		t.Fatalf("want the count and latest tool after the spinner, got %q", got)
	}
	if narrow := texts(b.Lines(30, th, 0)); !slices.Contains(narrow, "2 tool calls · Grep tool …") {
		t.Fatalf("want the tool preview to fit on one row, got %q", narrow)
	}
	b.AddEvent(model.Event{Kind: model.EventText, Text: "finished reply"})
	b.AddEvent(model.Event{Kind: model.EventTurnEnd})
	b.SetWorking(false)
	settled := texts(b.Lines(80, th, 0))
	if !slices.Contains(settled, "2 tool calls · done") {
		t.Fatalf("the footer should settle to done: %q", settled)
	}
}
