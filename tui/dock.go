package tui

type promptDock struct {
	rows []Line
}

func (a *App) syncPromptDock(w *Window, focused bool) {
	b := w.Buf
	if b.Kind != KindChat || a.mode == modeInsert || a.mode == modeCommand {
		return
	}
	width := a.textWidth(w)
	w.dock.rows = a.pluginWidgets("above_prompt", a.sessions[b.Session], width, focused).lines(width)
}

func (w *Window) displayLines(width int, th *Theme, spin int) []Line {
	rows := w.Buf.Lines(width, th, spin)
	// Two windows can have the same cached transcript and different widgets.
	return w.dock.appendTo(rows, len(w.Buf.blocks))
}

func (d *promptDock) appendTo(out []Line, block int) []Line {
	if len(d.rows) == 0 {
		return out
	}
	rows := make([]Line, 0, len(out)+1+len(d.rows))
	rows = append(rows, out...)
	rows = append(rows, Line{Block: block})
	for _, line := range d.rows {
		line.Block, line.Dock = block, true
		rows = append(rows, line)
	}
	return rows
}
