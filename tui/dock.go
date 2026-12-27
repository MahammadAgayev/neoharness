package tui

import "reflect"

type promptDock struct {
	plugins []Line
}

func (a *App) syncPromptDock(w *Window, focused bool) {
	b := w.Buf
	if b.Kind != KindChat || a.mode == modeInsert || a.mode == modeCommand {
		return
	}
	rows := a.pluginLines("above_prompt", a.sessions[b.Session], a.textWidth(w), focused)
	if !reflect.DeepEqual(rows, b.dock.plugins) {
		b.dock.plugins, b.dirty = rows, true
	}
}

func (d *promptDock) appendTo(out []Line, block, width int) []Line {
	if len(d.plugins) == 0 {
		return out
	}
	out = append(out, Line{Block: block})
	for _, row := range d.plugins {
		wrapped := wrap(row.Spans, width, nil, nil)
		if len(wrapped) == 0 {
			wrapped = []Line{{}}
		}
		for _, line := range wrapped {
			line.Item, line.Block, line.Dock = row.Item, block, true
			out = append(out, line)
		}
	}
	return out
}
