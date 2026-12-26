package tui

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/MahammadAgayev/neoharness/api/model"
)

const todoRow = "\x00todo"

// A task summary can supply the same status in the dock and the sessions list.
type taskSummary interface {
	spans(w int, count, current string, th *Theme) []Span
}

// promptDock holds the rows between the transcript and the prompt.
type promptDock struct {
	recap    string
	todos    []model.Todo
	todoOpen bool
	todoPast bool // A message came after the list was done.
	summary  taskSummary
}

func (a *App) syncPromptDock(w *Window) {
	b := w.Buf
	v, ok := a.sessions[b.Session]
	recap := ""
	if b.Kind == KindChat && ok && a.recapOpen[a.recapKey(v.Name)] && v.State != model.StateRunning {
		recap = v.Recap
	}
	b.SetRecap(recap)
	if b.Kind == KindChat {
		a.syncTaskSummary(b, v)
	}
	w.recapShown = recap != ""
}

func (a *App) syncTaskSummary(b *Buffer, v model.SessionView) {
	if a.taskSummary != nil && a.mode != modeInsert && a.mode != modeCommand {
		summary := a.taskSummary(v)
		if !reflect.DeepEqual(b.dock.summary, summary) {
			b.dock.summary, b.dirty = summary, true
		}
	}
}

func (a *App) sessionTaskSummary(v model.SessionView, w int) []Span {
	done, cur := todoSummary(v.Todos)
	var count string
	if len(v.Todos) > 0 {
		count = fmt.Sprintf("%d/%d", done, len(v.Todos))
	}
	if v.State != model.StateFailed && v.State != model.StateWaiting {
		b := a.chat(v.Name)
		a.syncTaskSummary(b, v)
		if spans := b.dock.summarySpans(w, count, cur, a.th); len(spans) > 0 {
			return spans
		}
	}
	if count == "" {
		return nil
	}
	if cur == "" {
		return []Span{{count + " done", a.th.Fg3}}
	}
	return []Span{{count + " · ", a.th.Fg3}, {cur, a.th.Fg2}}
}

func (d *promptDock) summarySpans(w int, count, current string, th *Theme) []Span {
	if d.summary == nil {
		return nil
	}
	return d.summary.spans(w, count, current, th)
}

func (d *promptDock) appendTo(out []Line, block, w int, th *Theme) []Line {
	rows, tasks := d.recapLines(w, th), d.todoLines(w, th)
	if len(rows) > 0 && len(tasks) > 0 {
		rows = append(rows, Line{})
	}
	rows = append(rows, tasks...)
	if len(rows) == 0 {
		return out
	}
	for i := range rows {
		rows[i].Block, rows[i].Dock = block, true
	}
	out = append(out, Line{Block: block})
	return append(out, rows...)
}

func (d *promptDock) recapLines(w int, th *Theme) []Line {
	if d.recap == "" {
		return nil
	}
	rows := wrap([]Span{{"※ recap: ", th.Fg3}, {d.recap, th.Fg3}}, w, nil, []Span{{"  ", th.Fg3}})
	if len(rows) > 4 {
		rows = rows[:4]
		rows[3].Spans = append(clone(rows[3].Spans), Span{"…", th.Fg3})
	}
	return rows
}

func (d *promptDock) todoLines(w int, th *Theme) []Line {
	in := []Span{{"  ", th.Fg}}
	if len(d.todos) == 0 || d.todoPast && !d.todoOpen {
		if spans := d.summarySpans(w-2, "", "", th); len(spans) > 0 {
			return []Line{{Prefix: in, Spans: spans}}
		}
		return nil
	}
	done, cur := todoSummary(d.todos)
	count := fmt.Sprintf("%d of %d", done, len(d.todos))
	fold, head := "▸ ", []Span{{count, th.Fg3}}
	if d.todoOpen {
		fold = "▾ "
	} else if cur != "" {
		head = append(head, Span{" · ", th.Fg3}, Span{cur, th.Fg})
	}
	var rows []Line
	if spans := d.summarySpans(w-4, count, cur, th); len(spans) > 0 {
		rows = []Line{{Prefix: in, Spans: append([]Span{{fold, th.Fg3}}, spans...)}}
	} else {
		rows = wrap(append([]Span{{fold, th.Fg3}}, head...), w, in, append(clone(in), Span{"  ", th.Fg}))
	}
	if d.todoOpen {
		for _, t := range d.todos {
			pre := append(clone(in), Span{"  ", th.Fg})
			rows = append(rows, wrap(todoItem(t, th.Fg2, th), w, pre, append(clone(pre), Span{"  ", th.Fg}))...)
		}
	}
	for i := range rows {
		rows[i].Item = todoRow
	}
	return rows
}

func (d *promptDock) newMessage() {
	if !d.todoPast && len(d.todos) != 0 {
		done, _ := todoSummary(d.todos)
		d.todoPast = done == len(d.todos)
	}
}

// SetRecap shows a recap at the top of the prompt dock; "" hides it.
func (b *Buffer) SetRecap(text string) {
	if b.dock.recap != text {
		b.dock.recap, b.dirty = text, true
	}
}

func (b *Buffer) SetTodos(todos []model.Todo) {
	if !slices.Equal(b.dock.todos, todos) {
		b.dock.todos, b.dock.todoPast = todos, false
		b.dirty = true
	}
}

// ToggleTodo opens or closes the todo list above the prompt; false when empty.
func (b *Buffer) ToggleTodo() bool {
	if len(b.dock.todos) == 0 {
		return false
	}
	b.dock.todoOpen = !b.dock.todoOpen
	b.dirty = true
	return true
}
