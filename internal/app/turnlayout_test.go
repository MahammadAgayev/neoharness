package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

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
		if id, ok := strings.CutPrefix(l.Item, buffers.ToolRow); ok {
			ids = append(ids, id)
		}
	}
	if !slices.Equal(ids, []string{"read", "edit"}) {
		t.Fatalf("tool rows = %q, want both tools in call order", ids)
	}
}
