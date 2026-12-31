package editor

import (
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// The prompt is the end of a chat buffer, as in Neovim chat plugins: in
// Normal mode the cursor goes into it with j or G and out with k or gg, and
// file editing commands also work in the prompt. While the cursor is there,
// Window.Cur and Col are a prompt row and column, and ChatCur, chatCol keep
// the place in the transcript.

// PromptRows are the prompt's screen rows: each line of the message wrapped
// to textW cells. Src is the line, 1-based, and Off the rune where the row
// starts, as in a file's rows. A wrapped row keeps its trailing space,
// so a column maps to one rune.
func (ed *Editor) PromptRows(w *Window, textW int) []styled.Line {
	mark := styled.Width(ed.Th.Marker())
	inset := []styled.Span{{Text: strings.Repeat(" ", mark), Style: ed.Th.Fg}}
	var rows []styled.Line
	for li, l := range w.Buf.Prompt().Src {
		starts := append(buffers.WrapRunes(l, max(textW-mark, 8)), len(l))
		for i, s := range starts[:len(starts)-1] {
			rows = append(rows, styled.Line{Prefix: inset, Spans: []styled.Span{{Text: string(buffers.Drawn(l[s:starts[i+1]])), Style: ed.Th.Fg}}, Src: li + 1, Off: s})
		}
	}
	return rows
}

// transcriptKeys leave the prompt first: they read or move in the transcript.
var transcriptKeys = map[string]bool{
	"/": true, "?": true, "n": true, "N": true, "]m": true, "[m": true, "gO": true, "gg": true,
	"za": true, "zt": true, "zz": true, "zb": true, "<C-d>": true, "<C-u>": true, "<C-f>": true,
	"<C-b>": true, "<PageUp>": true, "<PageDown>": true, "m": true, "'": true, "`": true,
	"%": true, "gx": true, "gf": true,
}
