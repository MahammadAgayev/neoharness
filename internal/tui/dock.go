package tui

import (
	"github.com/MahammadAgayev/neoharness/internal/styled"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// screenRows are the rows of a window: its buffer's, then the dock, the
// widgets a chat window keeps above its prompt. The two stay apart, so a
// widget costs no copy of a long transcript, and two windows can show one
// transcript with other widgets.
type screenRows struct {
	text, dock []styled.Line
}

func (r screenRows) len() int { return len(r.text) + len(r.dock) }

func (r screenRows) at(i int) styled.Line {
	if i < len(r.text) {
		return r.text[i]
	}
	return r.dock[i-len(r.text)]
}

// dockFrom is the first row of the widgets, after the blank row that parts
// them from the text.
func (r screenRows) dockFrom() int { return min(len(r.text)+1, r.len()) }

// all is every row as one list, for what reads them all.
func (r screenRows) all() []styled.Line {
	if len(r.dock) == 0 {
		return r.text
	}
	return append(r.text[:len(r.text):len(r.text)], r.dock...)
}

func (a *App) syncPromptDock(w *Window, focused bool) {
	if w.Buf.Kind != buffers.KindChat {
		return
	}
	w.dock = nil
	rows := a.dockRows(w, focused)
	if len(rows) == 0 {
		return
	}
	w.dock = append(make([]styled.Line, 1, len(rows)+1), rows...)
	for i := range w.dock {
		w.dock[i].Block = w.Buf.Chat().Blocks()
	}
}

func (w *Window) displayLines(width int, th *styled.Theme, spin int) screenRows {
	return screenRows{w.Buf.Lines(width, th, spin), w.dock}
}
