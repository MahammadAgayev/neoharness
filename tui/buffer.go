package tui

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

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/oneline"
)

// BufKind is what a buffer shows. Every view in the TUI is a buffer; the
// kind decides how it is filled and what <CR> does on a line.
type BufKind int

const (
	KindSessions BufKind = iota
	KindChat
	KindMessages
	KindHelp
	KindArtifact
	// KindDiff is the newer version of an artifact beside its source in
	// diff mode.
	KindDiff
	// KindCost is what the project, or every project, cost.
	KindCost
	// KindTodo is a session's todo list.
	KindTodo
	// KindTool is what tool calls did, read-only: a diff or an output.
	KindTool
	// KindAllSessions is every project and its sessions, read-only.
	KindAllSessions
	// KindGit is :diff, the project's work tree with its diffs inline.
	KindGit
)

type blockKind int

const (
	bRaw blockKind = iota
	bMessage
	bText
	bTools
	bError
	bPermission
	bAnswer
	bAsk
	bProgress
	bNote
	bShell
	bArtifact
	// bNotice is what the coordinator told the person with notify.
	bNotice
	// bKey is a row of :help: a key and what it does, or a heading when
	// there is no key.
	bKey
	// bAgents is the subagents a turn started, a row each.
	bAgents
	// bTurnEnd closes a turn: when it ended and how long it ran.
	bTurnEnd
)

// subRow is one subagent of a bAgents block, by the tool call that
// started it.
type subRow struct {
	id string
	s  model.Subagent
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
	// needsYou marks a notice the person must act on.
	needsYou bool
	// options are a question's choices.
	options []string
	art     model.Artifact
	tools   []toolCall
	subs    []subRow
	live    bool
	open    bool
	// brief is a coordinator's message long enough to fold, as of the last
	// render.
	brief bool
	// foldable makes a long message fold as a brief does: a subagent's.
	foldable bool
	raw      []Line
	cacheW   int
	cache    []Line
}

// Prompt is the editable region at the end of a chat buffer.
type Prompt struct {
	Text []rune
	Cur  int
	// Images are the pictures :image put in, by the number of their token;
	// sent is the last message that went with images, so taking it back
	// brings them back.
	Images map[int][]byte
	sent   sentImages
	// ed runs Normal mode changes on the text, with their undo.
	ed *Editor
}

type sentImages struct {
	text   string
	images map[int][]byte
}

// Buffer is a named, append-mostly list of blocks.
type Buffer struct {
	Name      string
	Kind      BufKind
	Workspace string
	Session   string
	Artifact  string
	// Title names a KindTool buffer; changes are the rows where its
	// changes start, for ]c and [c.
	Title   string
	changes []int
	Prompt  *Prompt
	// Edit is an artifact's source.
	Edit *Editor
	// diffOf is the source a KindDiff buffer is beside.
	diffOf *Editor
	// git is what a KindGit buffer shows.
	git *gitView
	// marks are m's places, a line and a column; ' is the place before the
	// last jump.
	marks map[rune][2]int

	blocks  []*block
	history chatHistory
	// pending are a chat's queued messages, shown after the transcript
	// until the turn that reads them starts.
	pending []model.Event
	// working is set while the chat's session has a turn running.
	working bool
	// todos is the session's todo list, shown after the queue while it has
	// open items; todoOpen unfolds it.
	todos    []model.Todo
	todoOpen bool
	progress *model.Progress
	// children are the events of each subagent, by the tool call that
	// started it; they are its own work, not the chat's.
	children map[string][]model.Event
	// grew counts what the chat got, so a window knows that something came
	// after it was last at the end, whatever the width.
	grew int
	// subagents are the subagents the server says run now.
	subagents map[string]bool
	// todoPast says a message came after the list was done, so the folded
	// line no longer shows.
	todoPast bool
	// turnFrom is when the running turn's first message came; zero between
	// turns.
	turnFrom time.Time
	// recap is the recap the dock shows above the todo line; "" when closed.
	recap string
	// stream is the reply the session writes now, from the server's deltas; the
	// finished text event replaces it.
	stream  string
	turns   bool
	lines   []Line
	linesW  int
	dirty   bool
	layouts [2]chatLayout
}

func newBuffer(name string, kind BufKind) *Buffer {
	return &Buffer{Name: name, Kind: kind, dirty: true}
}

func newChat(workspace, session string) *Buffer {
	b := newBuffer(chatName(workspace, session), KindChat)
	b.Workspace, b.Session = workspace, session
	b.Prompt = &Prompt{}
	return b
}

func chatName(workspace, session string) string { return "neoharness://" + workspace + "/" + session }

func newArtifact(workspace, name string) *Buffer {
	b := newBuffer(artifactName(workspace, name), KindArtifact)
	b.Workspace, b.Artifact = workspace, name
	return b
}

func artifactName(workspace, name string) string {
	return "neoharness://" + workspace + "/artifacts/" + name
}

// SetDoc gives an artifact buffer the server's newest version. Unsaved changes
// stay; :w merges them with it.
func (b *Buffer) SetDoc(a model.Artifact, text string) {
	e := b.Edit
	switch {
	case e == nil:
		b.Edit = newEditor(a.Name, text, a.Version)
	case !e.Dirty:
		if text != e.Text() {
			e.Src = nil
			for _, l := range strings.Split(text, "\n") {
				e.Src = append(e.Src, []rune(l))
			}
			e.rev++
		}
		e.Base, e.saved = a.Version, text
	}
	b.Edit.art = a
	// The meta line changes; it is not a change of the text.
	b.Edit.cacheW = 0
	b.dirty = true
}

// SetLines replaces the buffer's content with fixed lines.
func (b *Buffer) SetLines(lines []Line) {
	b.blocks = []*block{{kind: bRaw, raw: lines}}
	b.changedBlock(0)
}

// Lines returns the buffer rendered at width w.
func (b *Buffer) Lines(w int, th *Theme, spin int) []Line {
	if b.Edit != nil {
		return b.Edit.render(w, th)
	}
	live := b.Live()
	if !b.dirty && !live && b.linesW == w {
		return b.lines
	}
	var out []Line
	var hasFooter bool
	var layout *chatLayout
	if b.Kind == KindChat {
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
		out = append(out, Line{Block: len(b.blocks)}, Line{Block: len(b.blocks),
			Prefix: []Span{{"  " + spinner[spin%len(spinner)] + " ", ink}},
			Spans:  []Span{{"working", th.Fg2}}})
	}
	for _, e := range b.pending {
		bar := []Span{{"▎ ", th.Fg3}}
		label := "queued"
		if e.From != model.User {
			label = "queued from " + e.From
		}
		rows := []Line{{}, {Prefix: bar, Spans: []Span{{label, th.Fg3.Italic(true)}}}}
		for _, l := range strings.Split(e.Text, "\n") {
			rows = append(rows, wrap([]Span{{l, th.Fg3}}, w, bar, bar)...)
		}
		for i, l := range rows {
			l.Block = len(b.blocks)
			if i > 0 {
				l.Item = queuedRow + e.At.Format(time.RFC3339Nano)
			}
			out = append(out, l)
		}
	}
	dock := append(b.recapLines(w, th), b.todoLines(w, th)...)
	if len(dock) > 0 {
		out = append(out, Line{Block: len(b.blocks)})
		out = append(out, dock...)
	}
	b.lines, b.linesW, b.dirty = out, w, false
	if layout != nil {
		clear(layout.lines[min(len(out), len(layout.lines)):])
		layout.lines = out
	}
	return out
}

func (b *Buffer) appendBlock(out []Line, i, w int, th *Theme, spin int) []Line {
	bl := b.blocks[i]
	if i > 0 && bl.kind != bRaw && !b.joins(i) {
		out = append(out, Line{Block: i})
	}
	for _, l := range bl.render(w, th, spin) {
		l.Block = i
		out = append(out, l)
	}
	return out
}

func (b *Buffer) appendStream(out []Line, c *chatLayout, w int, th *Theme, spin int) []Line {
	if c.stream != b.stream {
		c.stream, c.streamRows = b.stream, nil
		if b.stream != "" {
			c.streamRows = (&block{kind: bText, text: b.stream}).renderFresh(w, th, spin)
		}
	}
	if b.stream == "" {
		return out
	}
	out = append(out, Line{Block: len(b.blocks)})
	for _, l := range c.streamRows {
		l.Block = len(b.blocks)
		out = append(out, l)
	}
	return out
}

// todoLines are the chat's todo list above the prompt: one line, folded,
// with the count and the item in hand; unfolded, every item. A done list
// shows until the next message.
func (b *Buffer) todoLines(w int, th *Theme) []Line {
	in := []Span{{"  ", th.Fg}}
	if len(b.todos) == 0 || b.todoPast && !b.todoOpen {
		if spans := progressSpans(b.progress, w-2, "", th); len(spans) > 0 {
			return []Line{{Prefix: in, Spans: spans, Block: len(b.blocks), Item: progressRow}}
		}
		return nil
	}
	done, cur := todoSummary(b.todos)
	count := fmt.Sprintf("%d of %d", done, len(b.todos))
	fold, head := "▸ ", []Span{{count, th.Fg3}}
	if b.todoOpen {
		fold = "▾ "
	} else if cur != "" {
		head = append(head, Span{" · ", th.Fg3}, Span{cur, th.Fg})
	}
	rows := wrap(append([]Span{{fold, th.Fg3}}, head...), w, in, append(clone(in), Span{"  ", th.Fg}))
	if spans := progressSpans(progressDetail(b.progress, cur), w-4, count, th); len(spans) > 0 {
		rows = []Line{{Prefix: in, Spans: append([]Span{{fold, th.Fg3}}, spans...)}}
	}
	if b.todoOpen {
		for _, t := range b.todos {
			mark, ms, ts := "○ ", th.Fg2, th.Fg2
			switch t.State {
			case model.TodoDone:
				mark, ms, ts = "✓ ", th.Fg3, th.Fg3.StrikeThrough(true)
			case model.TodoActive:
				mark, ms, ts = "● ", th.Run, th.Fg
			}
			pre := append(clone(in), Span{"  ", th.Fg})
			rows = append(rows, wrap([]Span{{mark, ms}, {t.Text, ts}}, w, pre, append(clone(pre), Span{"  ", th.Fg}))...)
		}
	}
	for i := range rows {
		rows[i].Block = len(b.blocks)
		rows[i].Item = todoRow
	}
	return rows
}

func todosDone(todos []model.Todo) bool {
	for _, t := range todos {
		if t.State != model.TodoDone {
			return false
		}
	}
	return len(todos) > 0
}

// recapLines are the recap at the top of the prompt dock: dim text that
// stays above the prompt, as in Claude Code, cut at 4 rows.
func (b *Buffer) recapLines(w int, th *Theme) []Line {
	if b.recap == "" {
		return nil
	}
	rows := wrap([]Span{{"※ recap: ", th.Fg3}, {b.recap, th.Fg3}}, w, nil, []Span{{"  ", th.Fg3}})
	if len(rows) > 4 {
		rows = rows[:4]
		rows[3].Spans = append(clone(rows[3].Spans), Span{"…", th.Fg3})
	}
	for i := range rows {
		rows[i].Block, rows[i].Item = len(b.blocks), recapRow
	}
	return rows
}

// SetStream shows the reply the session writes now; "" drops it.
func (b *Buffer) SetStream(text string) {
	if b.stream != text {
		b.stream = text
		b.dirty = true
		b.grew++
	}
}

// SetRecap shows a recap at the top of the prompt dock; "" hides it.
func (b *Buffer) SetRecap(text string) {
	if b.recap != text {
		b.recap = text
		b.dirty = true
	}
}

// lastMessage is the block of the last message to the session, from anyone;
// -1 when there is none.
func (b *Buffer) lastMessage() int {
	for i := len(b.blocks) - 1; i >= 0; i-- {
		if b.blocks[i].kind == bMessage {
			return i
		}
	}
	return -1
}

// SetPending shows a chat's queued messages after its transcript.
func (b *Buffer) SetPending(evs []model.Event) {
	if !reflect.DeepEqual(b.pending, evs) {
		b.pending = evs
		b.dirty = true
	}
}

// SetTodos shows the session's todo list above the prompt.
func (b *Buffer) SetTodos(todos []model.Todo) {
	if !slices.Equal(b.todos, todos) {
		b.todos, b.todoPast = todos, false
		b.dirty = true
	}
}

// ToggleTodo opens or closes the todo list above the prompt; false when
// there is none.
func (b *Buffer) ToggleTodo() bool {
	if len(b.todos) == 0 {
		return false
	}
	b.todoOpen = !b.todoOpen
	b.dirty = true
	return true
}

// SetSubagents tells a chat which subagents its session runs now.
func (b *Buffer) SetSubagents(ids []string) {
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
func (b *Buffer) subRunning(id string, s model.Subagent) bool {
	return s.State == model.SubagentRunning && b.subagents[id]
}

// markLive brings a group's rows up to the server's list, and drops the
// group's render when one changed.
func (b *Buffer) markLive(i int) {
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
func (b *Buffer) setSubagent(id string, s model.Subagent) {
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
func (b *Buffer) foldAgents() {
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
func (b *Buffer) SetWorking(on bool) {
	if b.working != on {
		b.working = on
		b.dirty = true
	}
}

// waiting reports whether a turn runs and nothing in it spins yet: claude
// takes seconds to start and to think, and the chat must show that it heard.
func (b *Buffer) waiting() bool {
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
func (b *Buffer) joins(i int) bool {
	k := b.blocks[i].kind
	return (k == bPermission || k == bAnswer) && b.blocks[i-1].kind == bPermission || k == bKey
}

// Live reports whether something in the buffer animates.
func (b *Buffer) Live() bool {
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
func (b *Buffer) Toggle(i int) bool {
	if i < 0 || i >= len(b.blocks) {
		return false
	}
	if bl := b.blocks[i]; bl.kind != bTools && bl.kind != bShell && bl.kind != bAgents && !bl.brief {
		return false
	}
	b.blocks[i].open = !b.blocks[i].open
	b.blocks[i].cache = nil
	b.changedBlock(i)
	return true
}

// briefRows is the most rows of a coordinator's message that show unfolded.
const briefRows = 3

func (b *Buffer) push(bl *block) {
	b.blocks = append(b.blocks, bl)
	b.dirty = true
}

func (b *Buffer) last() *block {
	if len(b.blocks) == 0 {
		return nil
	}
	return b.blocks[len(b.blocks)-1]
}

// settle stops every activity line except, if the session is running, the
// last one. Used after loading history, which may end mid-turn.
func (b *Buffer) settle(running bool) {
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

func (b *Buffer) endLive() {
	if l := b.last(); l != nil && l.live {
		l.live = false
		l.cache = nil
		b.changedBlock(len(b.blocks) - 1)
	}
}

// AddEvent appends a transcript event.
func (b *Buffer) AddEvent(e model.Event) {
	if e.Parent != "" {
		if b.children == nil {
			b.children = map[string][]model.Event{}
		}
		b.children[e.Parent] = append(b.children[e.Parent], e)
		return
	}
	b.grew++
	switch e.Kind {
	case model.EventSubagent:
		if e.Subagent != nil {
			b.setSubagent(e.ID, *e.Subagent)
		}
	case model.EventMessage:
		if b.turnFrom.IsZero() {
			b.turnFrom = e.At
		}
		b.endLive()
		b.push(&block{kind: bMessage, from: e.From, text: e.Text})
		b.todoPast = b.todoPast || todosDone(b.todos)
		if e.From == model.User {
			b.foldAgents()
		}
	case model.EventText:
		b.endLive()
		b.stream = ""
		b.push(&block{kind: bText, text: e.Text})
	case model.EventTool:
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
	case model.EventToolDone:
		if i, k := b.toolByID(e.ID); i >= 0 {
			bl := b.blocks[i]
			bl.tools[k].added, bl.tools[k].removed, bl.tools[k].rows = e.Added, e.Removed, e.Rows
			bl.cache = nil
			b.changedBlock(i)
		}
	case model.EventTurnEnd:
		// A question or permission card after the tool calls is the last
		// block, so ending only the last one left the tools spinning.
		b.settle(false)
		b.push(&block{kind: bTurnEnd, text: turnEnd(b.turnFrom, e.At)})
		b.turnFrom = time.Time{}
	case model.EventError:
		b.turnFrom = time.Time{}
		b.settle(false)
		b.push(&block{kind: bError, text: e.Text})
	case model.EventPermission:
		b.push(&block{kind: bPermission, from: e.Tool, text: e.Detail})
	case model.EventAnswer:
		for i := len(b.blocks) - 1; i >= 0; i-- {
			if bl := b.blocks[i]; bl.kind == bPermission && bl.text2 == "" {
				bl.text2 = e.Text
				bl.cache = nil
				b.changedBlock(i)
				return
			}
		}
		b.push(&block{kind: bAnswer, text: e.Text})
	case model.EventAsk:
		b.push(&block{kind: bAsk, text: e.Text, options: e.Options})
	case model.EventProgress:
		b.push(&block{kind: bProgress, text: e.Text})
	case model.EventNote:
		b.push(&block{kind: bNote, text: e.Text})
	case model.EventNotice:
		b.push(&block{kind: bNotice, text: e.Text, needsYou: e.NeedsYou})
	case model.EventShell:
		for i, bl := range b.blocks {
			if bl.kind == bShell && bl.id == e.ID {
				bl.text2, bl.exit, bl.live, bl.cache = e.Text, e.Exit, false, nil
				b.changedBlock(i)
				return
			}
		}
		b.endLive()
		b.push(&block{kind: bShell, id: e.ID, text: e.Detail, live: true})
	case model.EventArtifact:
		b.endLive()
		b.push(&block{kind: bArtifact, art: model.Artifact{Name: e.Detail, Title: e.Text, Version: e.Version, UserEdit: e.From == model.User}})
	case model.EventClear:
		b.blocks = nil
		b.resetChatLayout()
		b.push(&block{kind: bNote, text: e.Text})
	case model.EventTakeBack:
		for i := len(b.blocks) - 1; i >= 0; i-- {
			if bl := b.blocks[i]; bl.kind == bMessage && bl.from == model.User && bl.text == e.Text {
				b.blocks = slices.Delete(b.blocks, i, i+1)
				b.changedBlock(i)
				break
			}
		}
	}
}

func (bl *block) render(w int, th *Theme, spin int) []Line {
	if bl.kind == bRaw {
		return bl.raw
	}
	// A group with a running subagent pulses, so it renders each frame.
	if !bl.animated() && bl.cache != nil && bl.cacheW == w {
		return bl.cache
	}
	lines := bl.renderFresh(w, th, spin)
	if len(lines) > 0 && (bl.kind == bMessage || bl.kind == bText || bl.kind == bAsk) {
		lines[0].Msg = true
	}
	bl.cache, bl.cacheW = lines, w
	return lines
}

func (bl *block) renderFresh(w int, th *Theme, spin int) []Line {
	pad := []Span{{"  ", th.Fg}}
	switch bl.kind {
	case bMessage:
		if bl.from == model.User {
			// What you typed shows as you typed it: a * is a *.
			bar := []Span{{promptMark, th.Accent}}
			var lines []Line
			for _, l := range strings.Split(bl.text, "\n") {
				rows := wrap([]Span{{l, th.Fg}}, w, bar, bar)
				if len(rows) == 0 {
					rows = []Line{{Prefix: bar}}
				}
				lines = append(lines, rows...)
			}
			return lines
		}
		bar := []Span{{"▎ ", th.Peer}}
		label := Line{Prefix: bar, Spans: []Span{{"from " + bl.from, th.Peer.Italic(true)}}}
		body := renderMarkdown(bl.text, w, th, bar)
		// A long brief would push the session's own work below the fold.
		bl.brief = (bl.from == model.Coordinator || bl.foldable) && len(body) > briefRows
		if bl.brief {
			if !bl.open {
				label.Spans = append(label.Spans, Span{" · brief ▸", th.Fg3})
				return []Line{label}
			}
			label.Spans = append(label.Spans, Span{" · brief ▾", th.Fg3})
		}
		return append([]Line{label}, body...)
	case bText:
		if lines, ok := renderJSON(bl.text, w, th, pad); ok {
			return lines
		}
		return renderMarkdown(bl.text, w, th, pad)
	case bTools:
		return bl.renderTools(w, th, spin)
	case bAgents:
		return bl.renderAgents(w, th, spin)
	case bError:
		return wrap([]Span{{bl.text, th.Alert}}, w, []Span{{"  ✗ ", th.Alert}}, []Span{{"    ", th.Alert}})
	case bPermission:
		if bl.text2 == "" {
			return wrap([]Span{{shortTool(bl.from), th.Fg2}, {"  " + bl.text, th.Fg}}, w,
				[]Span{{"  ◆ ", th.Wait}}, []Span{{"    ", th.Fg}})
		}
		st := th.Fg3
		if strings.HasPrefix(bl.text2, string(model.Deny)) {
			st = th.Alert
		}
		tool, tail := shortTool(bl.from), "  · "+bl.text2
		spans := []Span{{tool, th.Fg3}}
		if bl.text != "" {
			spans = append(spans, Span{"  " + truncate(bl.text, w-4-width(tool)-2-width(tail)), th.Fg3})
		}
		spans = append(spans, Span{tail, st})
		return []Line{{Prefix: []Span{{"    ", th.Fg3}}, Spans: spans}}
	case bAnswer:
		st := th.Done
		if strings.HasPrefix(bl.text, string(model.Deny)) {
			st = th.Alert
		}
		return wrap([]Span{{bl.text, st}}, w, []Span{{"    ↳ ", th.Fg3}}, []Span{{"      ", th.Fg}})
	case bAsk:
		// The open question shows as the card; a question in the chat is
		// answered and no longer waits, so it leaves the wait ink.
		bar := []Span{{"▎ ", th.Fg3}}
		label := Line{Prefix: bar, Spans: []Span{{"question", th.Fg3.Italic(true)}}}
		lines := append([]Line{label}, renderMarkdown(bl.text, w, th, bar)...)
		return append(lines, optionLines(bl.options, w, th, th.Fg3, bar)...)
	case bProgress:
		return wrap([]Span{{bl.text, th.Fg2}}, w, []Span{{"  ↳ ", th.Run}}, []Span{{"    ", th.Fg}})
	case bTurnEnd:
		return []Line{{Prefix: pad, Spans: []Span{{bl.text, th.Fg3}}}}
	case bNote:
		return wrap([]Span{{bl.text, th.Fg3.Italic(true)}}, w, []Span{{"  — ", th.Fg3}}, []Span{{"    ", th.Fg}})
	case bNotice:
		glyph := th.Run
		if bl.needsYou {
			glyph = th.Wait
		}
		return wrap([]Span{{"notified you: ", th.Fg3}, {bl.text, th.Fg2}}, w, []Span{{"  ↗ ", glyph}}, []Span{{"    ", th.Fg}})
	case bShell:
		return bl.renderShell(w, th, spin)
	case bKey:
		if bl.text == "" {
			return wrap([]Span{{bl.text2, th.Fg3}}, w, pad, pad)
		}
		// The keys take a column when the window has room for it; else the
		// text goes on the next line.
		if w >= keyCol+30 {
			return wrap([]Span{{bl.text2, th.Fg2}}, w, []Span{{"  ", th.Fg}, {bl.text + strings.Repeat(" ", max(keyCol-2-width(bl.text), 1)), th.Accent}},
				[]Span{{strings.Repeat(" ", keyCol), th.Fg}})
		}
		in := []Span{{"      ", th.Fg}}
		return append(wrap([]Span{{bl.text, th.Accent}}, w, pad, pad), wrap([]Span{{bl.text2, th.Fg2}}, w, in, in)...)
	case bArtifact:
		spans := []Span{{bl.art.Title, th.Fg}, {"  · artifact", th.Fg3}}
		if bl.art.Version > 1 {
			spans = append(spans, Span{" v" + strconv.Itoa(bl.art.Version), th.Fg3})
		}
		if bl.art.UserEdit {
			spans = append(spans, Span{" · edited by you", th.Fg3})
		}
		return wrap(spans, w, []Span{{"  ◇ ", th.Run}}, []Span{{"    ", th.Fg}})
	}
	return nil
}

// keyCol is where the text of a :help row starts.
const keyCol = 31

// shellLines is how many lines of a `!` command's output show before za.
const shellLines = 10

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func (bl *block) renderShell(w int, th *Theme, spin int) []Line {
	mark := Span{"  ! ", th.Peer}
	if bl.live {
		mark = Span{"  " + spinner[spin%len(spinner)] + " ", th.Run}
	}
	lines := wrap([]Span{{bl.text, th.Fg2}}, w, []Span{mark}, []Span{{"    ", th.Fg}})
	out := strings.Split(strings.TrimRight(bl.text2, "\n"), "\n")
	if bl.text2 == "" {
		out = nil
	}
	hidden := 0
	if !bl.open && len(out) > shellLines {
		hidden = len(out) - shellLines
		out = out[:shellLines]
	}
	pad := []Span{{"    ", th.Fg}}
	for _, l := range out {
		l = ansi.ReplaceAllString(l, "")
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:]
		}
		l = strings.ReplaceAll(l, "\t", "    ")
		lines = append(lines, wrap([]Span{{l, th.Fg3}}, w, pad, pad)...)
	}
	if hidden > 0 {
		lines = append(lines, Line{Prefix: pad, Spans: []Span{{fmt.Sprintf("… %d more lines · za", hidden), th.Fg3.Italic(true)}}})
	}
	if bl.exit != 0 && !bl.live {
		lines = append(lines, Line{Prefix: pad, Spans: []Span{{"exit " + strconv.Itoa(bl.exit), th.Alert}}})
	}
	return lines
}

// failTool marks the tool call with this ID as failed.
func (b *Buffer) failTool(id, why string) {
	if i, k := b.toolByID(id); i >= 0 {
		bl := b.blocks[i]
		bl.tools[k].failed = cmp.Or(why, "failed")
		bl.cache = nil
		b.changedBlock(i)
	}
}

// toolByID finds a tool call by its ID, newest first.
func (b *Buffer) toolByID(id string) (int, int) {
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

// agentRow is the Item of a subagent's row, before its id: <CR> opens it.
const agentRow = "\x00agent:"

// renderAgents is the group's head, its counts, and a row per subagent in
// fixed columns, so a row that changes moves nothing.
func (bl *block) renderAgents(w int, th *Theme, spin int) []Line {
	running, done, failed, ended := 0, 0, 0, 0
	for _, r := range bl.subs {
		switch st := r.s.State; {
		case r.live:
			running++
		case st == model.SubagentRunning:
			ended++
		case st == model.SubagentDone:
			done++
		case st == model.SubagentFailed:
			failed++
		}
	}
	count := fmt.Sprintf("%d subagents", len(bl.subs))
	if len(bl.subs) == 1 {
		count = "1 subagent"
	}
	head := []Span{{count, th.Fg3}}
	if running > 0 {
		head = append(head, Span{fmt.Sprintf(" · %d running", running), th.Fg3})
	}
	if done > 0 {
		head = append(head, Span{fmt.Sprintf(" · %d done", done), th.Fg3})
	}
	if failed > 0 {
		head = append(head, Span{fmt.Sprintf(" · %d failed", failed), th.Alert})
	}
	if ended > 0 {
		head = append(head, Span{fmt.Sprintf(" · %d ended", ended), th.Fg3})
	}
	fold := "  ▸ "
	if bl.open {
		fold = "  ▾ "
	}
	lines := []Line{{Prefix: []Span{{fold, th.Fg3}}, Spans: head}}
	if !bl.open {
		return lines
	}
	nameW := 0
	for _, r := range bl.subs {
		nameW = max(nameW, width(r.s.Name))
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
		case s.State == model.SubagentRunning:
			mid = "ended with its session"
		case s.State == model.SubagentDone:
			glyph, mid = "✓", oneline.First(s.Summary)
		case s.State == model.SubagentFailed:
			glyph, gst, mid, mst = "✗", th.Alert, "failed", th.Alert
			if l := oneline.First(s.Summary); l != "" {
				mid += " · " + l
			}
		default:
			mid = "stopped"
		}
		if s.State != model.SubagentRunning && !s.Started.IsZero() && s.Ended.After(s.Started) {
			// It no longer changes, so seconds do not tick.
			if d := s.Ended.Sub(s.Started); d < time.Minute {
				tail += fmt.Sprintf(" · %ds", int(d.Seconds()))
			} else {
				tail += " · " + elapsed(d)
			}
		}
		nm := truncate(s.Name, nameW)
		nm += strings.Repeat(" ", nameW-width(nm))
		// The middle stops short of a wide window, so the count stays near.
		midW := min(max(w-8-nameW-4-width(tail), 4), 56)
		md := truncate(mid, midW)
		md += strings.Repeat(" ", midW-width(md))
		lines = append(lines, Line{Prefix: []Span{{"      " + glyph + " ", gst}}, Spans: []Span{
			{nm, name}, {"  " + md + "  ", mst}, {tail, th.Fg3},
		}, Item: agentRow + r.id})
	}
	return lines
}

func (bl *block) renderTools(w int, th *Theme, spin int) []Line {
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
	var mark []Span
	if c := changed(added, removed); c != "" {
		mark = []Span{{" · " + c, th.Fg3}}
	}
	if failed > 0 {
		mark = append(mark, Span{fmt.Sprintf(" · %d failed", failed), th.Alert})
	}
	var head Line
	switch {
	case bl.live:
		tool, tail := shortTool(last.tool), "  · "+count
		head = Line{Prefix: []Span{{"  " + spinner[spin%len(spinner)] + " ", th.Run}}, Spans: []Span{
			{tool, th.Fg2},
			{"  " + truncate(shortTools(last.detail), w-4-width(tool)-2-width(tail)), th.Fg3},
			{tail, th.Fg3},
		}}
	case bl.open:
		head = Line{Prefix: []Span{{"  ▾ ", th.Fg3}}, Spans: append([]Span{{count, th.Fg3}}, mark...)}
	default:
		head = Line{Prefix: []Span{{"  ▸ ", th.Fg3}}, Spans: append([]Span{{count, th.Fg3}}, mark...)}
	}
	lines := []Line{head}
	if bl.open {
		for _, t := range bl.tools {
			detail := th.Fg3
			if t.failed != "" {
				// A curly line in alert says which call failed, as a
				// spell checker marks a word; plain where the terminal has no curl.
				detail = detail.Underline(tcell.UnderlineStyleCurly, fgOf(th.Alert))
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
			lines = append(lines, Line{Prefix: []Span{{"      ", th.Fg}}, Spans: []Span{
				{shortTool(t.tool), th.Fg2},
				{"  " + truncate(shortTools(t.detail), max(w-24-width(tail), 10)), detail},
				{tail, th.Fg3},
			}, Item: toolRow + t.id})
			if t.failed != "" {
				// The reason wraps, at most three rows: it says why.
				why := truncate(strings.Join(strings.Fields(t.failed), " "), 3*max(w-12, 10))
				lines = append(lines, wrap([]Span{{why, th.Alert}}, w, []Span{{"        ✗ ", th.Alert}}, []Span{{"          ", th.Alert}})...)
			}
		}
	}
	return lines
}

// shortTool shows an MCP tool as server·tool instead of mcp__server__tool.
// mcpName is an MCP tool's full name inside a text.
var mcpName = regexp.MustCompile(`mcp__([A-Za-z0-9_-]+?)__([A-Za-z0-9_-]+)`)

// shortTools writes the MCP tool names in a tool call's detail as
// shortTool does: ToolSearch's select:mcp__neoharness__x.
func shortTools(s string) string { return mcpName.ReplaceAllString(s, "$1·$2") }

func shortTool(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			return server + "·" + tool
		}
	}
	return name
}

// optionLines are a question's choices, numbered as the person answers
// them, the number muted.
func optionLines(opts []string, w int, th *Theme, ink tcell.Style, prefix []Span) []Line {
	var out []Line
	for i, o := range opts {
		spans := []Span{{strconv.Itoa(i+1) + " ", th.Fg3}, {o, ink}}
		out = append(out, wrap(spans, w, prefix, append(clone(prefix), Span{"  ", th.Fg}))...)
	}
	return out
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
