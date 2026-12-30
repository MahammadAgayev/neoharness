package tui

import (
	"github.com/MahammadAgayev/neoharness/internal/styled"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

type promptDock struct {
	rows []styled.Line
}

func (a *App) syncPromptDock(w *Window, focused bool) {
	if w.Buf.Kind == buffers.KindChat {
		w.dock.rows = a.dockRows(w, focused)
	}
}

func (w *Window) displayLines(width int, th *styled.Theme, spin int) []styled.Line {
	rows := w.Buf.Lines(width, th, spin)
	if len(w.dock.rows) == 0 {
		return rows
	}
	// Two windows can have the same cached transcript and different widgets.
	return w.dock.appendTo(rows, w.Buf.Chat().Blocks())
}

func (d *promptDock) appendTo(out []styled.Line, block int) []styled.Line {
	rows := make([]styled.Line, 0, len(out)+1+len(d.rows))
	rows = append(rows, out...)
	rows = append(rows, styled.Line{Block: block})
	for _, line := range d.rows {
		line.Block, line.Dock = block, true
		rows = append(rows, line)
	}
	return rows
}
