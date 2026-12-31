package buffers

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/shared/oneline"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

type blockKind int

const (
	bMessage blockKind = iota
	bText
	bTools
	bError
	bPermission
	bAnswer
	bNote
	bShell
	// bAgents is the subagents a turn started, a row each.
	bAgents
	// bTurnEnd closes a turn: when it ended and how long it ran.
	bTurnEnd
)

// subRow is one subagent of a bAgents block, by the tool call that
// started it.
type subRow struct {
	id string
	s  protocol.Subagent
	// live says it runs: its last event says so and the server lists it.
	live bool
}

// toolCall is one tool call; failed holds why it failed or was denied.
// added, removed and rows describe its result.
type toolCall struct {
	tool, detail, id, failed string
	added, removed, rows     int
}

// block is one logical piece of a transcript. It renders itself to lines and
// caches them per width, so appending to a long transcript only renders the
// new block.
type block struct {
	kind  blockKind
	from  string
	text  string
	text2 string // a permission's answer, a shell command's output
	id    string
	exit  int
	tools []toolCall
	subs  []subRow
	live  bool
	open  bool
	// peerOpen belongs to the chronological turn's first peer message.
	peerOpen bool
	// brief is an agent's message long enough to fold, as of the last render.
	brief  bool
	cacheW int
	cache  []styled.Line
}

// Chat is a transcript, a list of blocks, and the prompt under it.
type Chat struct {
	// flat shows the blocks as they came, with no turns: a subagent's work.
	flat   bool
	Prompt *Prompt

	blocks  []*block
	history chatHistory
	// pending are the queued messages, shown after the transcript until the
	// turn that reads them starts.
	pending []protocol.Event
	// working is set while the session has a turn running.
	working bool
	// children are the events of each subagent, by the tool call that
	// started it; they are its own work, not the chat's.
	children map[string][]protocol.Event
	// Grew counts what the chat got, so a window knows that something came
	// after it was last at the end, whatever the width.
	Grew int
	// subagents are the subagents the server says run now.
	subagents map[string]bool
	// turnFrom is when the running turn's first message came; zero between
	// turns.
	turnFrom time.Time
	// stream is the reply the session writes now, from the server's deltas; the
	// finished text event replaces it.
	stream  string
	turns   bool
	lines   []styled.Line
	linesW  int
	dirty   bool
	layouts [2]chatLayout
}

func NewChat(workspace, session string) *Buffer {
	b := New(ChatName(workspace, session), KindChat, &Chat{Prompt: &Prompt{Editor: promptText("")}})
	b.Workspace, b.Session = workspace, session
	return b
}

// ChatName is neoharness://project/session. A session can have any slug as its
// name, so another buffer needs a name that no project and session can make.
func ChatName(workspace, session string) string { return "neoharness://" + workspace + "/" + session }

// Lines is the transcript at width w.
func (b *Chat) Lines(w int, th *styled.Theme, spin int) []styled.Line {
	live := b.Live()
	if !b.dirty && !live && b.linesW == w {
		return b.lines
	}
	var out []styled.Line
	var hasFooter bool
	var layout *chatLayout
	if !b.flat {
		layout = b.chatLayout(w)
		if b.turns {
			out, hasFooter = b.turnLines(layout, w, th, spin)
		} else {
			out = b.chronologicalLines(layout, w, th, spin)
		}
	} else {
		for i := range b.blocks {
			out = b.appendBlock(out, i, w, th, spin)
		}
	}
	if !hasFooter && b.waiting() {
		ink := th.Run
		if b.turns {
			ink = th.Accent
		}
		out = append(out, styled.Line{Block: len(b.blocks)}, styled.Line{Block: len(b.blocks),
			Prefix: []styled.Span{{Text: "  " + styled.Spinner[spin%len(styled.Spinner)] + " ", Style: ink}},
			Spans:  []styled.Span{{Text: "working", Style: th.Fg2}}})
	}
	for _, e := range b.pending {
		bar := []styled.Span{{Text: "▎ ", Style: th.Fg3}}
		label := "queued"
		if e.From != protocol.User {
			label = "queued from " + e.From
		}
		rows := []styled.Line{{}, {Prefix: bar, Spans: []styled.Span{{Text: label, Style: th.Fg3.Italic(true)}}}}
		for _, l := range strings.Split(e.Text, "\n") {
			rows = append(rows, styled.Wrap([]styled.Span{{Text: l, Style: th.Fg3}}, w, bar, bar)...)
		}
		for i, l := range rows {
			l.Block = len(b.blocks)
			if i > 0 {
				l.Item = QueuedRow + e.At.Format(time.RFC3339Nano)
			}
			out = append(out, l)
		}
	}
	b.lines, b.linesW, b.dirty = out, w, false
	if layout != nil {
		clear(layout.lines[min(len(out), len(layout.lines)):])
		layout.lines = out
	}
	return out
}

func (b *Chat) appendBlock(out []styled.Line, i, w int, th *styled.Theme, spin int) []styled.Line {
	bl := b.blocks[i]
	if i > 0 && !b.joins(i) {
		out = append(out, styled.Line{Block: i})
	}
	for _, l := range bl.render(w, th, spin) {
		l.Block = i
		out = append(out, l)
	}
	return out
}

func (b *Chat) appendStream(out []styled.Line, c *chatLayout, w int, th *styled.Theme, spin int) []styled.Line {
	if c.stream != b.stream {
		c.stream, c.streamRows = b.stream, nil
		if b.stream != "" {
			c.streamRows = (&block{kind: bText, text: b.stream}).renderFresh(w, th, spin)
		}
	}
	if b.stream == "" {
		return out
	}
	out = append(out, styled.Line{Block: len(b.blocks)})
	for _, l := range c.streamRows {
		l.Block = len(b.blocks)
		out = append(out, l)
	}
	return out
}

// Redraw drops what the chat drew: the colors or the layout changed.
func (b *Chat) Redraw(turns bool) {
	b.turns = turns
	for _, bl := range b.blocks {
		bl.cache = nil
	}
	b.changedBlock(0)
}

// SetStream shows the reply the session writes now; "" drops it.
func (b *Chat) SetStream(text string) {
	if b.stream != text {
		b.stream = text
		b.dirty = true
		b.Grew++
	}
}

// Blocks is how many blocks the transcript has.
func (b *Chat) Blocks() int { return len(b.blocks) }

// Source is the text of a block as it was written, "" for one with none.
func (b *Chat) Source(i int) string {
	if i < 0 || i >= len(b.blocks) {
		return ""
	}
	return b.blocks[i].text
}

// FromSession says a block is a message of another session.
func (b *Chat) FromSession(i int) bool {
	return i >= 0 && i < len(b.blocks) && b.blocks[i].peerMessage()
}

// Width is the width the chat was last drawn at, 0 for never.
func (b *Chat) Width() int { return b.linesW }

// Queued is the person's newest message that waits for its turn.
func (b *Chat) Queued() (protocol.Event, bool) {
	for _, e := range slices.Backward(b.pending) {
		if e.From == protocol.User {
			return e, true
		}
	}
	return protocol.Event{}, false
}

// LastSaid is the last message to the session, when the person wrote it.
func (b *Chat) LastSaid() (string, bool) {
	i := b.lastMessage()
	if i < 0 || b.blocks[i].from != protocol.User {
		return "", false
	}
	return b.blocks[i].text, true
}

// ToolTitle names a tool call in a few words.
func (b *Chat) ToolTitle(id string) string {
	i, k := b.toolByID(id)
	if i < 0 {
		return "tool call"
	}
	call := b.blocks[i].tools[k]
	return shortTool(call.tool) + " " + ShortTools(call.detail)
}

// lastMessage is the block of the last message to the session, from anyone;
// -1 when there is none.
func (b *Chat) lastMessage() int {
	for i := len(b.blocks) - 1; i >= 0; i-- {
		if b.blocks[i].kind == bMessage {
			return i
		}
	}
	return -1
}

// SetPending shows a chat's queued messages after its transcript.
func (b *Chat) SetPending(evs []protocol.Event) {
	if !reflect.DeepEqual(b.pending, evs) {
		b.pending = evs
		b.dirty = true
	}
}

// SetSubagents tells a chat which subagents its session runs now.
func (b *Chat) SetSubagents(ids []string) {
	running := map[string]bool{}
	for _, id := range ids {
		running[id] = true
	}
	if !maps.Equal(b.subagents, running) {
		b.subagents, b.dirty = running, true
		for i := range b.blocks {
			b.markLive(i)
		}
	}
}

// subRunning says the subagent runs: its last event says so, and the server
// lists it.
func (b *Chat) subRunning(id string, s protocol.Subagent) bool {
	return s.State == protocol.SubagentRunning && b.subagents[id]
}

// markLive brings a group's rows up to the server's list, and drops the
// group's render when one changed.
func (b *Chat) markLive(i int) {
	bl := b.blocks[i]
	if bl.kind != bAgents {
		return
	}
	for k := range bl.subs {
		if live := b.subRunning(bl.subs[k].id, bl.subs[k].s); bl.subs[k].live != live {
			bl.subs[k].live, bl.cache = live, nil
			b.changedBlock(i)
		}
	}
}

// setSubagent changes a subagent's row in place, or adds it to the group of
// the turn that started it.
func (b *Chat) setSubagent(id string, s protocol.Subagent) {
	b.dirty = true
	turn := 0
	for i, bl := range b.blocks {
		if bl.kind == bMessage {
			turn = i
		}
		if bl.kind != bAgents {
			continue
		}
		for k := range bl.subs {
			if bl.subs[k].id == id {
				bl.subs[k].s, bl.cache = s, nil
				b.markLive(i)
				b.changedBlock(i)
				return
			}
		}
	}
	for i := turn; i < len(b.blocks); i++ {
		bl := b.blocks[i]
		if bl.kind == bAgents {
			bl.subs, bl.cache = append(bl.subs, subRow{id: id, s: s}), nil
			b.markLive(i)
			b.changedBlock(i)
			return
		}
	}
	b.push(&block{kind: bAgents, open: true, subs: []subRow{{id: id, s: s, live: b.subRunning(id, s)}}})
}

// foldAgents folds the groups whose subagents are all done: your message
// moves the window to the end, so nothing you look at moves.
func (b *Chat) foldAgents() {
	for i, bl := range b.blocks {
		if bl.kind == bAgents && bl.open && !bl.running() {
			bl.open, bl.cache = false, nil
			b.changedBlock(i)
		}
	}
}

// running says a subagent of the group still runs.
func (bl *block) running() bool {
	for _, r := range bl.subs {
		if r.live {
			return true
		}
	}
	return false
}

func (bl *block) animated() bool {
	return bl.live || bl.kind == bAgents && bl.running()
}

// SetWorking tells a chat whether its session has a turn running.
func (b *Chat) SetWorking(on bool) {
	if b.working != on {
		b.working = on
		b.dirty = true
	}
}

// waiting reports whether a turn runs and nothing in it spins yet: claude
// takes seconds to start and to think, and the chat must show that it heard.
func (b *Chat) waiting() bool {
	if !b.working || b.stream != "" {
		return false
	}
	for _, bl := range b.blocks {
		if bl.live {
			return false
		}
	}
	return true
}

// joins reports whether block i sits directly under the one before it,
// without a blank line: a run of permission lines reads as one list.
func (b *Chat) joins(i int) bool {
	k := b.blocks[i].kind
	return (k == bPermission || k == bAnswer) && b.blocks[i-1].kind == bPermission
}

// Live reports whether something in the chat animates.
func (b *Chat) Live() bool {
	if b.working {
		return true
	}
	for _, bl := range b.blocks {
		if bl.animated() {
			return true
		}
	}
	return false
}

// Toggle opens or closes the fold at a block.
func (b *Chat) Toggle(i int) bool {
	if i < 0 || i >= len(b.blocks) {
		return false
	}
	if !b.flat && !b.turns && b.blocks[i].peerMessage() {
		for j := i - 1; j >= 0 && b.blocks[j].kind == bMessage; j-- {
			if b.blocks[j].peerMessage() {
				i = j
			}
		}
		b.blocks[i].peerOpen = !b.blocks[i].peerOpen
		b.changedBlock(i)
		return true
	}
	if bl := b.blocks[i]; bl.kind != bTools && bl.kind != bShell && bl.kind != bAgents && !bl.brief {
		return false
	}
	b.blocks[i].open = !b.blocks[i].open
	b.blocks[i].cache = nil
	b.changedBlock(i)
	return true
}

// briefRows is the most rows of an agent's message that show unfolded.
const briefRows = 3

func (bl *block) peerMessage() bool { return bl.kind == bMessage && bl.from != protocol.User }

func (b *Chat) push(bl *block) {
	b.blocks = append(b.blocks, bl)
	b.dirty = true
}

func (b *Chat) last() *block {
	if len(b.blocks) == 0 {
		return nil
	}
	return b.blocks[len(b.blocks)-1]
}

// Stopped ends what animates: a stopped turn sends no turn end.
func (b *Chat) Stopped() { b.settle(false) }

// settle stops every activity line except, if the session is running, the
// last one. Used after loading history, which may end mid-turn.
func (b *Chat) settle(running bool) {
	if !running {
		b.SetStream("")
	}
	lastTools := -1
	for i, bl := range b.blocks {
		if bl.kind == bTools {
			lastTools = i
		}
	}
	for i, bl := range b.blocks {
		if bl.live && !(running && i == lastTools) {
			bl.live = false
			bl.cache = nil
			b.changedBlock(i)
		}
	}
	b.dirty = true
}

func (b *Chat) endLive() {
	if l := b.last(); l != nil && l.live {
		l.live = false
		l.cache = nil
		b.changedBlock(len(b.blocks) - 1)
	}
}

// AddEvent appends a transcript event.
func (b *Chat) AddEvent(e protocol.Event) {
	if e.Parent != "" {
		if b.children == nil {
			b.children = map[string][]protocol.Event{}
		}
		b.children[e.Parent] = append(b.children[e.Parent], e)
		return
	}
	b.Grew++
	switch e.Kind {
	case protocol.EventSubagent:
		if e.Subagent != nil {
			b.setSubagent(e.ID, *e.Subagent)
		}
	case protocol.EventMessage:
		if b.turnFrom.IsZero() {
			b.turnFrom = e.At
		}
		b.endLive()
		b.push(&block{kind: bMessage, from: e.From, text: e.Text})
		if e.From == protocol.User {
			b.foldAgents()
		}
	case protocol.EventText:
		b.endLive()
		b.stream = ""
		b.push(&block{kind: bText, text: e.Text})
	case protocol.EventTool:
		if e.Exit != 0 {
			b.failTool(e.ID, e.Text)
			return
		}
		if l := b.last(); l != nil && l.kind == bTools && l.live {
			l.tools = append(l.tools, toolCall{tool: e.Tool, detail: e.Detail, id: e.ID})
			l.cache = nil
			b.changedBlock(len(b.blocks) - 1)
			return
		}
		// Only the newest activity spins; a permission card between two tool
		// calls splits them into two blocks.
		for i, bl := range b.blocks {
			if bl.kind == bTools && bl.live {
				bl.live, bl.cache = false, nil
				b.changedBlock(i)
			}
		}
		b.push(&block{kind: bTools, live: true, tools: []toolCall{{tool: e.Tool, detail: e.Detail, id: e.ID}}})
	case protocol.EventToolDone:
		if i, k := b.toolByID(e.ID); i >= 0 {
			bl := b.blocks[i]
			bl.tools[k].added, bl.tools[k].removed, bl.tools[k].rows = e.Added, e.Removed, e.Rows
			bl.cache = nil
			b.changedBlock(i)
		}
	case protocol.EventTurnEnd:
		// A question or permission card after the tool calls is the last
		// block, so ending only the last one left the tools spinning.
		b.settle(false)
		b.push(&block{kind: bTurnEnd, text: turnEnd(b.turnFrom, e.At)})
		b.turnFrom = time.Time{}
	case protocol.EventError:
		b.turnFrom = time.Time{}
		b.settle(false)
		b.push(&block{kind: bError, text: e.Text})
	case protocol.EventPermission:
		b.push(&block{kind: bPermission, from: e.Tool, text: e.Detail})
	case protocol.EventAnswer:
		for i := len(b.blocks) - 1; i >= 0; i-- {
			if bl := b.blocks[i]; bl.kind == bPermission && bl.text2 == "" {
				bl.text2 = e.Text
				bl.cache = nil
				b.changedBlock(i)
				return
			}
		}
		b.push(&block{kind: bAnswer, text: e.Text})
	case protocol.EventNote:
		b.push(&block{kind: bNote, text: e.Text})
	case protocol.EventShell:
		for i, bl := range b.blocks {
			if bl.kind == bShell && bl.id == e.ID {
				bl.text2, bl.exit, bl.live, bl.cache = e.Text, e.Exit, false, nil
				b.changedBlock(i)
				return
			}
		}
		b.endLive()
		b.push(&block{kind: bShell, id: e.ID, text: e.Detail, live: true})
	case protocol.EventClear:
		b.blocks = nil
		b.resetChatLayout()
		b.push(&block{kind: bNote, text: e.Text})
	case protocol.EventTakeBack:
		for i := len(b.blocks) - 1; i >= 0; i-- {
			if bl := b.blocks[i]; bl.kind == bMessage && bl.from == protocol.User && bl.text == e.Text {
				b.blocks = slices.Delete(b.blocks, i, i+1)
				b.changedBlock(i)
				break
			}
		}
	}
}

func (bl *block) render(w int, th *styled.Theme, spin int) []styled.Line {
	// A group with a running subagent pulses, so it renders each frame.
	if !bl.animated() && bl.cache != nil && bl.cacheW == w {
		return bl.cache
	}
	lines := bl.renderFresh(w, th, spin)
	if len(lines) > 0 && (bl.kind == bMessage || bl.kind == bText) {
		lines[0].Msg = true
	}
	bl.cache, bl.cacheW = lines, w
	return lines
}

func (bl *block) renderFresh(w int, th *styled.Theme, spin int) []styled.Line {
	pad := []styled.Span{{Text: "  ", Style: th.Fg}}
	switch bl.kind {
	case bMessage:
		if bl.from == protocol.User {
			// What you typed shows as you typed it: a * is a *.
			bar := []styled.Span{{Text: th.Marker(), Style: th.Accent}}
			var lines []styled.Line
			for _, l := range strings.Split(bl.text, "\n") {
				// wrap drops the spaces a line starts with, so they go in front.
				in, indent := bar, 0
				l = untab(l)
				if n := len(l) - len(strings.TrimLeft(l, " ")); n > 0 && n < len(l) {
					in, l, indent = append(slices.Clone(bar), styled.Span{Text: strings.Repeat(" ", min(n, w/2)), Style: th.Fg}), l[n:], n
				}
				rows := styled.Wrap([]styled.Span{{Text: l, Style: th.Fg}}, w, in, in)
				if len(rows) == 0 {
					rows = []styled.Line{{Prefix: bar}}
				}
				rows[0].Indent = indent
				lines = append(lines, rows...)
			}
			return lines
		}
		return bl.renderPeer(w, th, true)
	case bText:
		if lines, ok := styled.RenderJSON(bl.text, w, th, pad); ok {
			return lines
		}
		return styled.RenderMarkdown(bl.text, w, th, pad)
	case bTools:
		return bl.renderTools(w, th, spin)
	case bAgents:
		return bl.renderAgents(w, th, spin)
	case bError:
		return styled.Wrap([]styled.Span{{Text: bl.text, Style: th.Alert}}, w, []styled.Span{{Text: "  ✗ ", Style: th.Alert}}, []styled.Span{{Text: "    ", Style: th.Alert}})
	case bPermission:
		if bl.text2 == "" {
			return styled.Wrap([]styled.Span{{Text: shortTool(bl.from), Style: th.Fg2}, {Text: "  " + bl.text, Style: th.Fg}}, w,
				[]styled.Span{{Text: "  ◆ ", Style: th.Wait}}, []styled.Span{{Text: "    ", Style: th.Fg}})
		}
		st := th.Fg3
		if strings.HasPrefix(bl.text2, string(protocol.Deny)) {
			st = th.Alert
		}
		tool, tail := shortTool(bl.from), "  · "+bl.text2
		spans := []styled.Span{{Text: tool, Style: th.Fg3}}
		if bl.text != "" {
			spans = append(spans, styled.Span{Text: "  " + styled.Truncate(bl.text, w-4-styled.Width(tool)-2-styled.Width(tail)), Style: th.Fg3})
		}
		spans = append(spans, styled.Span{Text: tail, Style: st})
		return []styled.Line{{Prefix: []styled.Span{{Text: "    ", Style: th.Fg3}}, Spans: spans}}
	case bAnswer:
		st := th.Done
		if strings.HasPrefix(bl.text, string(protocol.Deny)) {
			st = th.Alert
		}
		return styled.Wrap([]styled.Span{{Text: bl.text, Style: st}}, w, []styled.Span{{Text: "    ↳ ", Style: th.Fg3}}, []styled.Span{{Text: "      ", Style: th.Fg}})
	case bTurnEnd:
		return []styled.Line{{Prefix: pad, Spans: []styled.Span{{Text: bl.text, Style: th.Fg3}}}}
	case bNote:
		return styled.Wrap([]styled.Span{{Text: bl.text, Style: th.Fg3.Italic(true)}}, w, []styled.Span{{Text: "  — ", Style: th.Fg3}}, []styled.Span{{Text: "    ", Style: th.Fg}})
	case bShell:
		return bl.renderShell(w, th, spin)
	}
	return nil
}

func (bl *block) renderPeer(w int, th *styled.Theme, fold bool) []styled.Line {
	bar := []styled.Span{{Text: "▎ ", Style: th.Peer}}
	label := styled.Line{Prefix: bar, Spans: []styled.Span{{Text: "from " + bl.from, Style: th.Peer.Italic(true)}}}
	body := styled.RenderMarkdown(bl.text, w, th, bar)
	if fold {
		// A long brief would push the session's own work below the fold.
		bl.brief = len(body) > briefRows
		if bl.brief {
			label.Fold = true
			if !bl.open {
				label.Spans = append(label.Spans, styled.Span{Text: " · brief ▸", Style: th.Fg3})
				return []styled.Line{label}
			}
			label.Spans = append(label.Spans, styled.Span{Text: " · brief ▾", Style: th.Fg3})
		}
	}
	return append([]styled.Line{label}, body...)
}

// shellLines is how many lines of a `!` command's output show before za.
const shellLines = 10

var ANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func (bl *block) renderShell(w int, th *styled.Theme, spin int) []styled.Line {
	mark := styled.Span{Text: "  ! ", Style: th.Peer}
	if bl.live {
		mark = styled.Span{Text: "  " + styled.Spinner[spin%len(styled.Spinner)] + " ", Style: th.Run}
	}
	lines := styled.Wrap([]styled.Span{{Text: bl.text, Style: th.Fg2}}, w, []styled.Span{mark}, []styled.Span{{Text: "    ", Style: th.Fg}})
	out := strings.Split(strings.TrimRight(bl.text2, "\n"), "\n")
	if bl.text2 == "" {
		out = nil
	}
	hidden := 0
	if !bl.open && len(out) > shellLines {
		hidden = len(out) - shellLines
		out = out[:shellLines]
	}
	pad := []styled.Span{{Text: "    ", Style: th.Fg}}
	for _, l := range out {
		l = ANSI.ReplaceAllString(l, "")
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:]
		}
		l = strings.ReplaceAll(l, "\t", "    ")
		lines = append(lines, styled.Wrap([]styled.Span{{Text: l, Style: th.Fg3}}, w, pad, pad)...)
	}
	lines[0].Fold = len(out)+hidden > shellLines
	if hidden > 0 {
		lines = append(lines, styled.Line{Fold: true, Prefix: pad, Spans: []styled.Span{{Text: fmt.Sprintf("… %d more lines · za", hidden), Style: th.Fg3.Italic(true)}}})
	}
	if bl.exit != 0 && !bl.live {
		lines = append(lines, styled.Line{Prefix: pad, Spans: []styled.Span{{Text: "exit " + strconv.Itoa(bl.exit), Style: th.Alert}}})
	}
	return lines
}

// failTool marks the tool call with this ID as failed.
func (b *Chat) failTool(id, why string) {
	if i, k := b.toolByID(id); i >= 0 {
		bl := b.blocks[i]
		bl.tools[k].failed = cmp.Or(why, "failed")
		bl.cache = nil
		b.changedBlock(i)
	}
}

// toolByID finds a tool call by its ID, newest first.
func (b *Chat) toolByID(id string) (int, int) {
	for i := len(b.blocks) - 1; i >= 0 && id != ""; i-- {
		bl := b.blocks[i]
		for k := range bl.tools {
			if bl.tools[k].id == id {
				return i, k
			}
		}
	}
	return -1, 0
}

// changed is a tool call's lines as +12 −3, empty when it changed none.
func changed(added, removed int) string {
	var parts []string
	if added > 0 {
		parts = append(parts, "+"+strconv.Itoa(added))
	}
	if removed > 0 {
		parts = append(parts, "−"+strconv.Itoa(removed))
	}
	return strings.Join(parts, " ")
}

// AgentRow is the Item of a subagent's row, before its id: <CR> opens it.
const AgentRow = "\x00agent:"

// QueuedRow starts the Item of a queued message's rows, then when it was
// queued: <CR> on one sends the queue now, x or dd takes it back.
const QueuedRow = "\x00queued"

// ToolRow starts the Item of a tool call's row, then the call's ID: <CR> on
// one opens its diff or output.
const ToolRow = "\x00tool"

// renderAgents is the group's head, its counts, and a row per subagent in
// fixed columns, so a row that changes moves nothing.
func (bl *block) renderAgents(w int, th *styled.Theme, spin int) []styled.Line {
	running, done, failed, ended := 0, 0, 0, 0
	for _, r := range bl.subs {
		switch st := r.s.State; {
		case r.live:
			running++
		case st == protocol.SubagentRunning:
			ended++
		case st == protocol.SubagentDone:
			done++
		case st == protocol.SubagentFailed:
			failed++
		}
	}
	count := fmt.Sprintf("%d subagents", len(bl.subs))
	if len(bl.subs) == 1 {
		count = "1 subagent"
	}
	head := []styled.Span{{Text: count, Style: th.Fg3}}
	if running > 0 {
		head = append(head, styled.Span{Text: fmt.Sprintf(" · %d running", running), Style: th.Fg3})
	}
	if done > 0 {
		head = append(head, styled.Span{Text: fmt.Sprintf(" · %d done", done), Style: th.Fg3})
	}
	if failed > 0 {
		head = append(head, styled.Span{Text: fmt.Sprintf(" · %d failed", failed), Style: th.Alert})
	}
	if ended > 0 {
		head = append(head, styled.Span{Text: fmt.Sprintf(" · %d ended", ended), Style: th.Fg3})
	}
	fold := "  ▸ "
	if bl.open {
		fold = "  ▾ "
	}
	lines := []styled.Line{{Fold: true, Prefix: []styled.Span{{Text: fold, Style: th.Fg3}}, Spans: head}}
	if !bl.open {
		return lines
	}
	nameW := 0
	for _, r := range bl.subs {
		nameW = max(nameW, styled.Width(r.s.Name))
	}
	nameW = min(nameW, max(w/3, 12))
	for _, r := range bl.subs {
		s := r.s
		glyph, gst, name, mid, mst := "–", th.Fg3, th.Fg2, "", th.Fg3
		tail := fmt.Sprintf("%d tools", s.Tools)
		if s.Tools == 1 {
			tail = "1 tool"
		}
		switch {
		case r.live:
			glyph, gst, name, mid = "●", th.Run, th.Fg, cmp.Or(s.Doing, "starting")
			if spin/3%2 == 1 {
				glyph = "◉"
			}
		case s.State == protocol.SubagentRunning:
			mid = "ended with its session"
		case s.State == protocol.SubagentDone:
			glyph, mid = "✓", oneline.First(s.Summary)
		case s.State == protocol.SubagentFailed:
			glyph, gst, mid, mst = "✗", th.Alert, "failed", th.Alert
			if l := oneline.First(s.Summary); l != "" {
				mid += " · " + l
			}
		default:
			mid = "stopped"
		}
		if s.State != protocol.SubagentRunning && !s.Started.IsZero() && s.Ended.After(s.Started) {
			// It no longer changes, so seconds do not tick.
			if d := s.Ended.Sub(s.Started); d < time.Minute {
				tail += fmt.Sprintf(" · %ds", int(d.Seconds()))
			} else {
				tail += " · " + Elapsed(d)
			}
		}
		nm := styled.Truncate(s.Name, nameW)
		nm += strings.Repeat(" ", nameW-styled.Width(nm))
		// The middle stops short of a wide window, so the count stays near.
		midW := min(max(w-8-nameW-4-styled.Width(tail), 4), 56)
		md := styled.Truncate(mid, midW)
		md += strings.Repeat(" ", midW-styled.Width(md))
		lines = append(lines, styled.Line{Prefix: []styled.Span{{Text: "      " + glyph + " ", Style: gst}}, Spans: []styled.Span{
			{Text: nm, Style: name}, {Text: "  " + md + "  ", Style: mst}, {Text: tail, Style: th.Fg3},
		}, Item: AgentRow + r.id})
	}
	return lines
}

func (bl *block) renderTools(w int, th *styled.Theme, spin int) []styled.Line {
	n := len(bl.tools)
	last := bl.tools[n-1]
	count := fmt.Sprintf("%d tool calls", n)
	if n == 1 {
		count = "1 tool call"
	}
	failed, added, removed := 0, 0, 0
	for _, t := range bl.tools {
		if t.failed != "" {
			failed++
		}
		added, removed = added+t.added, removed+t.removed
	}
	var mark []styled.Span
	if c := changed(added, removed); c != "" {
		mark = []styled.Span{{Text: " · " + c, Style: th.Fg3}}
	}
	if failed > 0 {
		mark = append(mark, styled.Span{Text: fmt.Sprintf(" · %d failed", failed), Style: th.Alert})
	}
	var head styled.Line
	switch {
	case bl.live:
		tool, tail := shortTool(last.tool), "  · "+count
		head = styled.Line{Prefix: []styled.Span{{Text: "  " + styled.Spinner[spin%len(styled.Spinner)] + " ", Style: th.Run}}, Spans: []styled.Span{
			{Text: tool, Style: th.Fg2},
			{Text: "  " + styled.Truncate(ShortTools(last.detail), w-4-styled.Width(tool)-2-styled.Width(tail)), Style: th.Fg3},
			{Text: tail, Style: th.Fg3},
		}}
	case bl.open:
		head = styled.Line{Prefix: []styled.Span{{Text: "  ▾ ", Style: th.Fg3}}, Spans: append([]styled.Span{{Text: count, Style: th.Fg3}}, mark...)}
	default:
		head = styled.Line{Prefix: []styled.Span{{Text: "  ▸ ", Style: th.Fg3}}, Spans: append([]styled.Span{{Text: count, Style: th.Fg3}}, mark...)}
	}
	head.Fold = true
	lines := []styled.Line{head}
	if bl.open {
		for _, t := range bl.tools {
			detail := th.Fg3
			if t.failed != "" {
				// A curly line in alert says which call failed, as a
				// spell checker marks a word; plain where the terminal has no curl.
				detail = detail.Underline(tcell.UnderlineStyleCurly, styled.Foreground(th.Alert))
			}
			tail := changed(t.added, t.removed)
			switch {
			case tail != "":
			case t.rows == 1:
				tail = "1 row"
			case t.rows > 1:
				tail = strconv.Itoa(t.rows) + " rows"
			}
			if tail != "" {
				tail = "  " + tail
			}
			lines = append(lines, styled.Line{Prefix: []styled.Span{{Text: "      ", Style: th.Fg}}, Spans: []styled.Span{
				{Text: shortTool(t.tool), Style: th.Fg2},
				{Text: "  " + styled.Truncate(ShortTools(t.detail), max(w-24-styled.Width(tail), 10)), Style: detail},
				{Text: tail, Style: th.Fg3},
			}, Item: ToolRow + t.id})
			if t.failed != "" {
				// The reason wraps, at most three rows: it says why.
				why := styled.Truncate(strings.Join(strings.Fields(t.failed), " "), 3*max(w-12, 10))
				lines = append(lines, styled.Wrap([]styled.Span{{Text: why, Style: th.Alert}}, w, []styled.Span{{Text: "        ✗ ", Style: th.Alert}}, []styled.Span{{Text: "          ", Style: th.Alert}})...)
			}
		}
	}
	return lines
}

// shortTool shows an MCP tool as server·tool instead of mcp__server__tool.
// mcpName is an MCP tool's full name inside a text.
var mcpName = regexp.MustCompile(`mcp__([A-Za-z0-9_-]+?)__([A-Za-z0-9_-]+)`)

// ShortTools writes the MCP tool names in a tool call's detail as
// shortTool does: ToolSearch's select:mcp__neoharness__x.
func ShortTools(s string) string { return mcpName.ReplaceAllString(s, "$1·$2") }

func shortTool(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			return server + "·" + tool
		}
	}
	return name
}

// Elapsed is a time in whole minutes, so it changes once a minute and no
// seconds tick at the edge of the eye.
func Elapsed(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// turnEnd says when a turn ended and, when its start is known, how long it
// ran: "done 4:33 PM · 1m 45s". A day other than today shows its date.
func turnEnd(from, at time.Time) string {
	if at.IsZero() {
		return "done"
	}
	at = at.Local()
	layout := "3:04 PM"
	if y, m, d := at.Date(); y != time.Now().Year() || m != time.Now().Month() || d != time.Now().Day() {
		layout = "Jan 2 3:04 PM"
	}
	text := "done " + at.Format(layout)
	if from.IsZero() || !at.After(from) {
		return text
	}
	took := at.Sub(from).Round(time.Second)
	switch {
	case took < time.Minute:
		return fmt.Sprintf("%s · %ds", text, int(took.Seconds()))
	case took < time.Hour:
		return fmt.Sprintf("%s · %dm %ds", text, int(took.Minutes()), int(took.Seconds())%60)
	}
	return fmt.Sprintf("%s · %dh %dm", text, int(took.Hours()), int(took.Minutes())%60)
}
