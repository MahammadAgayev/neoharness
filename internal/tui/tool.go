package tui

import (
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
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
	i, k := chat.Chat().toolByID(id)
	title := "tool call"
	if i >= 0 {
		call := chat.Chat().blocks[i].tools[k]
		title = shortTool(call.tool) + " " + shortTools(call.detail)
	}
	b := a.toolBuf("neoharness://tool/"+chat.Session+"/"+id, chat, title)
	if len(r.Hunks) > 0 {
		s := &Scratch{}
		a.addDiff(s, r)
		b.Content = s
	} else {
		b.SetLines(a.outputLines(r))
	}
	a.showBuf(a.cur, b)
}

func (a *App) toolBuf(name string, chat *Buffer, title string) *Buffer {
	b, ok := a.bufs[name]
	if !ok {
		b = newBuffer(name, KindTool, nil)
		a.bufs[name] = b
	}
	b.Workspace, b.Session, b.Title = chat.Workspace, chat.Session, title
	return b
}

// addDiff adds a result's hunks to a tool buffer. Each row knows its file and
// its line in the new text, for gf.
func (a *App) addDiff(s *Scratch, r protocol.ToolResult) {
	th := a.th
	in := []styled.Span{{Text: " ", Style: th.Fg}}
	lines := s.lines
	if len(lines) > 0 {
		lines = append(lines, styled.Line{})
	}
	lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: r.File, Style: th.Fg}}, Item: r.File})
	for _, h := range r.Hunks {
		at := max(h.NewStart, 1)
		head := fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		if h.NewStart == 0 && h.OldStart == 0 && h.OldLines > 0 {
			head = "@@ line not known @@"
		}
		s.changes = append(s.changes, len(lines))
		lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: head, Style: th.Fg3}}, Item: r.File, Src: at})
		for _, l := range h.Lines {
			st := th.Fg2
			switch {
			case strings.HasPrefix(l, "+"):
				st = th.DiffAdd
			case strings.HasPrefix(l, "-"):
				st = th.DiffDelete
			}
			lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: strings.ReplaceAll(l, "\t", "    "), Style: st}}, Item: r.File, Src: at})
			if !strings.HasPrefix(l, "-") {
				at++
			}
		}
	}
	s.lines = lines
}

func (a *App) outputLines(r protocol.ToolResult) []styled.Line {
	th := a.th
	in := []styled.Span{{Text: " ", Style: th.Fg}}
	var lines []styled.Line
	if r.Cut > 0 {
		lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: fmt.Sprintf("%d KB cut from the middle", (r.Cut+1023)/1024), Style: th.Fg3.Italic(true)}}}, styled.Line{})
	}
	if r.Output == "" {
		return append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: "no output", Style: th.Fg3}}})
	}
	for _, l := range strings.Split(strings.TrimRight(r.Output, "\n"), "\n") {
		l = strings.ReplaceAll(ansi.ReplaceAllString(l, ""), "\t", "    ")
		lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: l, Style: th.Fg2}}})
	}
	return lines
}
