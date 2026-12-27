package tui

import "strings"

const promptMark = "▎ "

func (th *Theme) promptMarker() string {
	if th.PromptMarker != "" {
		return th.PromptMarker
	}
	return promptMark
}

// The prompt is the end of a chat buffer, as in Neovim chat plugins: in
// Normal mode the cursor goes into it with j or G and out with k or gg, and
// the motions and changes of an artifact's source work on it. While the
// cursor is there, Window.Cur and Col are a prompt row and column, and
// chatCur, chatCol keep the place in the transcript.

// promptRows are the prompt's screen rows: each line of the message wrapped
// to textW cells. Src is the line, 1-based, and Off the rune where the row
// starts, as in an artifact's rows. A wrapped row keeps its trailing space,
// so a column maps to one rune.
func (a *App) promptRows(w *Window, textW int) []Line {
	mark := width(a.th.promptMarker())
	inset := []Span{{strings.Repeat(" ", mark), a.th.Fg}}
	var rows []Line
	for li, l := range w.Buf.Prompt.Src {
		starts := append(wrapRunes(l, max(textW-mark, 8)), len(l))
		for i, s := range starts[:len(starts)-1] {
			rows = append(rows, Line{Prefix: inset, Spans: []Span{{string(l[s:starts[i+1]]), a.th.Fg}}, Src: li + 1, Off: s})
		}
	}
	return rows
}

// insertInPrompt is i a I A o O with the cursor in the prompt: Insert starts
// at the cursor, after it, at the line's start or end, or on a new line.
func (a *App) insertInPrompt(k rune) {
	w := a.cur
	e := w.Buf.Prompt.Editor
	at := e.posAt(a.promptRows(w, a.textWidth(w)), w.Cur, w.Col)
	e.Line, e.Off = at.line, at.off
	e.save()
	switch k {
	case 'a':
		e.Off = min(e.Off+1, len(e.Src[e.Line]))
	case 'I':
		e.Off = firstNonBlank(e.Src[e.Line])
	case 'A', 'o':
		e.Off = len(e.Src[e.Line])
	case 'O':
		e.Off = 0
	}
	if k == 'o' || k == 'O' {
		line := e.Line
		e.insertText("\n")
		if k == 'O' {
			e.Line, e.Off = line, 0
		}
	}
}

// transcriptKeys leave the prompt first: they read or move in the transcript.
var transcriptKeys = map[string]bool{
	"/": true, "?": true, "n": true, "N": true, "]m": true, "[m": true, "gO": true, "gg": true,
	"za": true, "zt": true, "zz": true, "zb": true, "<C-d>": true, "<C-u>": true, "<C-f>": true,
	"<C-b>": true, "<PageUp>": true, "<PageDown>": true, "m": true, "'": true, "`": true,
	"%": true, "gx": true, "gf": true,
}
