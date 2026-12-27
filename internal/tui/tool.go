package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// openTool shows what one tool call of the chat in the window did: its
// diff when it changed a file, else its output.
func (a *App) openTool(id string) {
	chat := a.cur.Buf
	r, err := a.c.Tool(chat.Workspace, chat.Session, id)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	i, k := chat.toolByID(id)
	title := "tool call"
	if i >= 0 {
		call := chat.blocks[i].tools[k]
		title = shortTool(call.tool) + " " + shortTools(call.detail)
	}
	b := a.toolBuf("neoharness://tool/"+chat.Session+"/"+id, chat, title)
	if len(r.Hunks) > 0 {
		b.SetLines(nil)
		a.addDiff(b, r)
	} else {
		b.SetLines(a.outputLines(r))
	}
	a.showBuf(a.cur, b)
}

// showTurnDiff is :diff: what the turn under the cursor changed, by file,
// each file's changes in the order they were made. A turn runs from a
// message, yours or another session's, to the next one; in the prompt, it
// is the last turn.
func (a *App) showTurnDiff() {
	chat := a.cur.Buf
	if chat.Kind != KindChat || len(chat.blocks) == 0 {
		a.notify(":diff turn works in a chat, on a turn", a.th.Fg3)
		return
	}
	at := min(a.line(a.cur).Block, len(chat.blocks)-1)
	if a.cur.inPrompt {
		at = len(chat.blocks) - 1
	}
	from, to := at, at+1
	for from > 0 && chat.blocks[from].kind != bMessage {
		from--
	}
	for to < len(chat.blocks) && chat.blocks[to].kind != bMessage {
		to++
	}
	var ids []string
	for _, bl := range chat.blocks[max(from, 0):to] {
		for _, t := range bl.tools {
			if t.added+t.removed > 0 {
				ids = append(ids, t.id)
			}
		}
		// The turn's subagents changed files for it too.
		for _, r := range bl.subs {
			for _, e := range chat.children[r.id] {
				if e.Kind == protocol.EventToolDone && e.Added+e.Removed > 0 {
					ids = append(ids, e.ID)
				}
			}
		}
	}
	var results []protocol.ToolResult
	for _, id := range ids {
		r, err := a.c.Tool(chat.Workspace, chat.Session, id)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		results = append(results, r)
	}
	if len(results) == 0 {
		a.notify("this turn changed no file", a.th.Fg3)
		return
	}
	var files []string
	for _, r := range results {
		if !slices.Contains(files, r.File) {
			files = append(files, r.File)
		}
	}
	slices.SortStableFunc(results, func(x, y protocol.ToolResult) int {
		return slices.Index(files, x.File) - slices.Index(files, y.File)
	})
	b := a.toolBuf("neoharness://diff/"+chat.Session, chat, chat.Session+" diff")
	b.SetLines(nil)
	for _, r := range results {
		a.addDiff(b, r)
	}
	a.showBuf(a.cur, b)
}

func (a *App) toolBuf(name string, chat *Buffer, title string) *Buffer {
	b, ok := a.bufs[name]
	if !ok {
		b = newBuffer(name, KindTool)
		a.bufs[name] = b
	}
	b.Workspace, b.Session, b.Title, b.changes = chat.Workspace, chat.Session, title, nil
	return b
}

// addDiff adds a result's hunks to a tool buffer. Each row knows its file and
// its line in the new text, for gf.
func (a *App) addDiff(b *Buffer, r protocol.ToolResult) {
	th := a.th
	in := []Span{{" ", th.Fg}}
	lines := b.blocks[0].raw
	if len(lines) > 0 {
		lines = append(lines, Line{})
	}
	lines = append(lines, Line{Prefix: in, Spans: []Span{{r.File, th.Fg}}, Item: r.File})
	for _, h := range r.Hunks {
		at := max(h.NewStart, 1)
		head := fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		if h.NewStart == 0 && h.OldStart == 0 && h.OldLines > 0 {
			head = "@@ line not known @@"
		}
		b.changes = append(b.changes, len(lines))
		lines = append(lines, Line{Prefix: in, Spans: []Span{{head, th.Fg3}}, Item: r.File, Src: at})
		for _, l := range h.Lines {
			st := th.Fg2
			switch {
			case strings.HasPrefix(l, "+"):
				st = th.Run
			case strings.HasPrefix(l, "-"):
				st = th.Fg3
			}
			lines = append(lines, Line{Prefix: in, Spans: []Span{{strings.ReplaceAll(l, "\t", "    "), st}}, Item: r.File, Src: at})
			if !strings.HasPrefix(l, "-") {
				at++
			}
		}
	}
	b.SetLines(lines)
}

func (a *App) outputLines(r protocol.ToolResult) []Line {
	th := a.th
	in := []Span{{" ", th.Fg}}
	var lines []Line
	if r.Cut > 0 {
		lines = append(lines, Line{Prefix: in, Spans: []Span{{fmt.Sprintf("%d KB cut from the middle", (r.Cut+1023)/1024), th.Fg3.Italic(true)}}}, Line{})
	}
	if r.Output == "" {
		return append(lines, Line{Prefix: in, Spans: []Span{{"no output", th.Fg3}}})
	}
	for _, l := range strings.Split(strings.TrimRight(r.Output, "\n"), "\n") {
		l = strings.ReplaceAll(ansi.ReplaceAllString(l, ""), "\t", "    ")
		lines = append(lines, Line{Prefix: in, Spans: []Span{{l, th.Fg2}}})
	}
	return lines
}
