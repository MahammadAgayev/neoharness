package tui

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func subagentName(session, id string) string { return "neoharness://agent/" + session + "/" + id }

// subagent is the state of a subagent of the chat, by the tool call that
// started it.
func (b *Buffer) subagent(id string) (model.Subagent, bool) {
	for _, bl := range b.blocks {
		if bl.kind != bAgents {
			continue
		}
		for _, r := range bl.subs {
			if r.id == id {
				return r.s, true
			}
		}
	}
	return model.Subagent{}, false
}

// openSubagent shows a subagent's own work in the window, read-only: its
// brief, its tool calls and its text, as in a chat.
func (a *App) openSubagent(id string) {
	chat := a.cur.Buf
	if _, ok := chat.subagent(id); !ok {
		return
	}
	b := a.toolBuf(subagentName(chat.Session, id), chat, "")
	a.fillSubagent(b, chat, id)
	a.showBuf(a.cur, b)
}

// refreshSubagent rebuilds a subagent's view, if it is open, as its work
// comes in.
func (a *App) refreshSubagent(session, id string) {
	if b, ok := a.bufs[subagentName(session, id)]; ok {
		a.fillSubagent(b, a.chat(session), id)
	}
}

func (a *App) fillSubagent(b, chat *Buffer, id string) {
	s, _ := chat.subagent(id)
	b.Title = s.Name + "  " + subagentState(s, chat.subAlive())
	b.blocks = nil
	if s.Prompt != "" {
		b.push(&block{kind: bMessage, from: chat.Session, text: s.Prompt, foldable: true})
	}
	last := ""
	for _, e := range chat.children[id] {
		e.Parent = ""
		b.AddEvent(e)
		if e.Kind == model.EventText {
			last = e.Text
		}
	}
	running := s.State == model.SubagentRunning && chat.subAlive()
	b.settle(running)
	// The report is often its last message; it shows once.
	if s.Summary != "" && s.Summary != last {
		b.push(&block{kind: bText, text: s.Summary})
	}
	b.dirty = true
}

// subagentState is what a subagent's status line says of it.
func subagentState(s model.Subagent, alive bool) string {
	tools := fmt.Sprintf("%d tools", s.Tools)
	if s.Tools == 1 {
		tools = "1 tool"
	}
	switch {
	case s.State == model.SubagentRunning && alive:
		return "● running · " + tools
	case s.State == model.SubagentRunning:
		return "– ended with its session · " + tools
	case s.State == model.SubagentDone:
		return "✓ done · " + tools
	case s.State == model.SubagentFailed:
		return "✗ failed · " + tools
	}
	return "– stopped · " + tools
}
