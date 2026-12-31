package app

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

const subagentPrefix = "neoharness://agent/"

func subagentName(session, id string) string { return subagentPrefix + session + "/" + id }

// openSubagent shows a subagent's own work in the window, read-only: its
// brief, its tool calls and its text, as in a chat.
func (a *App) openSubagent(id string) {
	chat := a.ed.Cur.Buf
	if _, _, ok := chat.Chat().Subagent(id); !ok {
		return
	}
	b := a.toolBuf(subagentName(chat.Session, id), chat, "")
	a.fillSubagent(b, chat, id)
	a.ed.ShowBuf(a.ed.Cur, b)
}

// refreshSubagent rebuilds a subagent's view, if it is open, as its work
// comes in.
func (a *App) refreshSubagent(session, id string) {
	if b, ok := a.bufs[subagentName(session, id)]; ok {
		a.fillSubagent(b, a.chat(session), id)
	}
}

func (a *App) fillSubagent(b, chat *buffers.Buffer, id string) {
	s, running, _ := chat.Chat().Subagent(id)
	b.Title = s.Name + "  " + subagentState(s, running)
	b.Content = chat.Chat().SubagentWork(id, chat.Session)
}

// subagentState is what a subagent's status line says of it.
func subagentState(s protocol.Subagent, running bool) string {
	tools := fmt.Sprintf("%d tools", s.Tools)
	if s.Tools == 1 {
		tools = "1 tool"
	}
	switch {
	case running:
		return "● running · " + tools
	case s.State == protocol.SubagentRunning:
		return "– ended with its session · " + tools
	case s.State == protocol.SubagentDone:
		return "✓ done · " + tools
	case s.State == protocol.SubagentFailed:
		return "✗ failed · " + tools
	}
	return "– stopped · " + tools
}
