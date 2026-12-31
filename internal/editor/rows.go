package editor

import "github.com/MahammadAgayev/neoharness/internal/styled"

// ScreenRows are the rows of a window: its buffer's, then the dock, the
// widgets a chat window keeps above its prompt. The two stay apart, so a
// widget costs no copy of a long transcript, and two windows can show one
// transcript with other widgets.
type ScreenRows struct {
	Text, dock []styled.Line
}

func (r ScreenRows) Len() int { return len(r.Text) + len(r.dock) }

func (r ScreenRows) At(i int) styled.Line {
	if i < len(r.Text) {
		return r.Text[i]
	}
	return r.dock[i-len(r.Text)]
}

// DockFrom is the first row of the widgets, after the blank row that parts
// them from the text.
func (r ScreenRows) DockFrom() int { return min(len(r.Text)+1, r.Len()) }

// All is every row as one list, for what reads them all.
func (r ScreenRows) All() []styled.Line {
	if len(r.dock) == 0 {
		return r.Text
	}
	return append(r.Text[:len(r.Text):len(r.Text)], r.dock...)
}

func (w *Window) DisplayLines(width int, th *styled.Theme, spin int) ScreenRows {
	return ScreenRows{w.Buf.Lines(width, th, spin), w.Dock}
}
