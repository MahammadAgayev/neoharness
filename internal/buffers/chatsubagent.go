package buffers

import (
	"maps"
	"slices"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Subagent is the state of a subagent of the chat, by the tool call that
// started it, and whether it runs.
func (b *Chat) Subagent(id string) (s protocol.Subagent, running, ok bool) {
	for _, bl := range b.blocks {
		if bl.kind != bAgents {
			continue
		}
		for _, r := range bl.subs {
			if r.id == id {
				return r.s, b.subRunning(id, r.s), true
			}
		}
	}
	return protocol.Subagent{}, false, false
}

// SubagentIDs are the subagents whose own work the chat has.
func (b *Chat) SubagentIDs() []string { return slices.Collect(maps.Keys(b.children)) }

// SubagentWork is a subagent's brief, its tool calls and its text, as a chat
// with no prompt; from is the session that started it.
func (b *Chat) SubagentWork(id, from string) *Chat {
	s, running, _ := b.Subagent(id)
	c := &Chat{flat: true}
	if s.Prompt != "" {
		c.push(&block{kind: bMessage, from: from, text: s.Prompt})
	}
	last := ""
	for _, e := range b.children[id] {
		e.Parent = ""
		c.AddEvent(e)
		if e.Kind == protocol.EventText {
			last = e.Text
		}
	}
	c.settle(running)
	// The report is often its last message; it shows once.
	if s.Summary != "" && s.Summary != last {
		c.push(&block{kind: bText, text: s.Summary})
	}
	return c
}
