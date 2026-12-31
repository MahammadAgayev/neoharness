package app

import (
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// openTool shows what one tool call of the chat in the window did: its
// diff when it changed a file, else its output.
func (a *App) openTool(id string) {
	chat := a.ed.Cur.Buf
	r, err := a.srv.Tool(chat.Workspace, chat.Session, id)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b := a.toolBuf("neoharness://tool/"+chat.Session+"/"+id, chat, chat.Chat().ToolTitle(id))
	if len(r.Hunks) > 0 {
		b.Content = a.diffLines(r)
	} else {
		b.SetLines(a.outputLines(r))
	}
	a.ed.ShowBuf(a.ed.Cur, b)
}

func (a *App) toolBuf(name string, chat *buffers.Buffer, title string) *buffers.Buffer {
	b, ok := a.bufs[name]
	if !ok {
		b = buffers.New(name, buffers.KindTool, nil)
		a.bufs[name] = b
	}
	b.Workspace, b.Session, b.Title = chat.Workspace, chat.Session, title
	return b
}

// diffLines is a result's hunks. Each row knows its file and
// its line in the new text, for gf.
func (a *App) diffLines(r protocol.ToolResult) *buffers.Scratch {
	th := a.th
	in := []styled.Span{{Text: " ", Style: th.Fg}}
	lines := []styled.Line{{Prefix: in, Spans: []styled.Span{{Text: r.File, Style: th.Fg}}, Item: r.File}}
	var changes []int
	for _, h := range r.Hunks {
		at := max(h.NewStart, 1)
		head := fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		if h.NewStart == 0 && h.OldStart == 0 && h.OldLines > 0 {
			head = "@@ line not known @@"
		}
		changes = append(changes, len(lines))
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
	return buffers.NewScratch(lines, changes)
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
		l = strings.ReplaceAll(buffers.ANSI.ReplaceAllString(l, ""), "\t", "    ")
		lines = append(lines, styled.Line{Prefix: in, Spans: []styled.Span{{Text: l, Style: th.Fg2}}})
	}
	return lines
}
