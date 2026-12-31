package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// A session can have any slug as its name, so no other buffer may have the
// name of a chat.
func TestASessionNamedAsAnotherBufferHasItsOwnChat(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.a.onView(protocol.SessionView{Name: "sessions", State: protocol.StateRunning})
	if h.a.chat("sessions").Chat() == nil {
		t.Fatal("the session named sessions has no chat")
	}
	h.a.srv.workspace = "buffer"
	h.a.openUIBuffer(&protocol.UIBuffer{Name: "spend"})
	if h.a.chat("spend").Chat() == nil {
		t.Fatal("a plugin's buffer took the name of a chat")
	}
}

func TestAResizeKeepsTheHelpCursorOnItsText(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("<Esc>", ":help", "<CR>")
	for i, l := range h.a.ed.Cur.Buf.Lines(h.a.ed.TextWidth(h.a.ed.Cur), h.a.th, 0) {
		if strings.Contains(l.Text(), ":reload") {
			h.a.ed.Cur.Cur = i
		}
	}
	h.a.draw()
	h.s.SetSize(50, 36)
	h.a.draw()
	if got := h.a.ed.Line(h.a.ed.Cur).Text(); !strings.Contains(got, ":reload") {
		t.Fatalf("the cursor went from :reload to %q", got)
	}
}

func TestAPluginBufferOpenedAgainKeepsTheCursor(t *testing.T) {
	h := start(t)
	h.openDemo()
	buf := &protocol.UIBuffer{Name: "spend"}
	for i := range 20 {
		buf.Lines = append(buf.Lines, protocol.UILine{Spans: []protocol.WidgetSpan{{Text: fmt.Sprint("row ", i)}}})
	}
	h.press("<Esc>")
	h.a.openUIBuffer(buf)
	h.a.draw()
	h.press("5", "j")
	h.a.openUIBuffer(buf)
	at := h.a.ed.Cur.Cur
	// The key comes before the next draw.
	h.press("j")
	if h.a.ed.Cur.Cur != at+1 || h.a.ed.Cur.Buf.Kind != buffers.KindPlugin {
		t.Fatalf("j went from row %d to %d", at, h.a.ed.Cur.Cur)
	}
}
