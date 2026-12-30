package tui

type promptDock struct {
	rows []Line
}

func (a *App) syncPromptDock(w *Window, focused bool) {
	if w.Buf.Kind == KindChat {
		w.dock.rows = a.dockRows(w, focused)
	}
}

func (w *Window) displayLines(width int, th *Theme, spin int) []Line {
	rows := w.Buf.Lines(width, th, spin)
	if len(w.dock.rows) == 0 {
		return rows
	}
	// Two windows can have the same cached transcript and different widgets.
	return w.dock.appendTo(rows, len(w.Buf.Chat().blocks))
}

func (d *promptDock) appendTo(out []Line, block int) []Line {
	rows := make([]Line, 0, len(out)+1+len(d.rows))
	rows = append(rows, out...)
	rows = append(rows, Line{Block: block})
	for _, line := range d.rows {
		line.Block, line.Dock = block, true
		rows = append(rows, line)
	}
	return rows
}
