package app

import (
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

type evModelChoices struct {
	picker  *picker
	buf     *buffers.Buffer
	choices protocol.Choices
	err     error
}

func (evModelChoices) When() time.Time { return time.Now() }

func (a *App) pickModel(b *buffers.Buffer) {
	a.openPicker("loading models", func(string) []pickItem { return nil })
	p := a.picker
	go func() {
		c, err := a.srv.Choices(b.Workspace, b.Session)
		a.s.Post(evModelChoices{p, b, c, err})
	}()
}

func (a *App) showModelChoices(ev evModelChoices) {
	if a.picker != ev.picker {
		return
	}
	if ev.err != nil || len(ev.choices.Models) == 0 {
		a.closePicker()
		msg := "No models listed; use /model <name>."
		if ev.err != nil {
			msg = ev.err.Error()
		}
		a.notify(msg, a.th.Alert)
		return
	}
	title := "model"
	if ev.choices.Model != "" {
		title += " · " + ev.choices.Model
	}
	var items []pickItem
	for _, m := range ev.choices.Models {
		detail := m.Label
		if detail == "" || detail == m.Name {
			detail = m.Version
		}
		if detail == m.Name {
			detail = ""
		}
		items = append(items, pickItem{label: m.Name, detail: detail, run: func() {
			if err := a.srv.Send(ev.buf.Workspace, ev.buf.Session, "/model "+m.Name); err != nil {
				a.notify(err.Error(), a.th.Alert)
			}
		}})
	}
	p := a.picker
	p.title, p.all = title, len(items)
	p.source = func(q string) []pickItem { return fuzzy(items, q) }
	p.refresh()
}
