package tui

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
)

func todoName(workspace, session string) string {
	return "neoharness://" + workspace + "/todo/" + session
}

// showTodo shows a session's todo list in the window: the named session, the
// one the window shows, or the one that moved last.
func (a *App) showTodo(session string) {
	if session == "" {
		session = a.lastSession()
		if a.cur.Buf.Kind == KindChat {
			session = a.cur.Buf.Session
		}
	}
	v, ok := a.sessions[session]
	if !ok {
		a.notify("no session "+session, a.th.Alert)
		return
	}
	name := todoName(a.workspace, session)
	b, ok := a.bufs[name]
	if !ok {
		b = newBuffer(name, KindTodo)
		b.Workspace, b.Session = a.workspace, session
		a.bufs[name] = b
	}
	b.SetLines(a.todoLines(v.Todos))
	a.cur.show(b)
	a.cur.Follow = false
}

// refreshTodo follows a session's todo list while it is open.
func (a *App) refreshTodo(v model.SessionView) {
	if b, ok := a.bufs[todoName(a.workspace, v.Name)]; ok {
		b.SetLines(a.todoLines(v.Todos))
	}
}

func todoSummary(todos []model.Todo) (done int, cur string) {
	for _, t := range todos {
		switch {
		case t.State == model.TodoDone:
			done++
		case cur == "" || t.State == model.TodoActive:
			cur = t.Text
		}
	}
	return done, cur
}

func (a *App) todoLines(todos []model.Todo) []Line {
	th := a.th
	in := []Span{{" ", th.Fg}}
	if len(todos) == 0 {
		return []Line{{Prefix: in, Spans: []Span{{"no todo list yet", th.Fg3}}}}
	}
	var out []Line
	for _, t := range todos {
		out = append(out, Line{Prefix: in, Spans: todoItem(t, th.Fg, th)})
	}
	done, _ := todoSummary(todos)
	return append(out, Line{}, Line{Prefix: in, Spans: []Span{{fmt.Sprintf("%d of %d done", done, len(todos)), th.Fg2}}})
}

func todoItem(t model.Todo, idle tcell.Style, th *Theme) []Span {
	switch t.State {
	case model.TodoDone:
		return []Span{{"✓ ", th.Fg3}, {t.Text, th.Fg3.StrikeThrough(true)}}
	case model.TodoActive:
		return []Span{{"● ", th.Run}, {t.Text, th.Fg}}
	default:
		return []Span{{"○ ", idle}, {t.Text, idle}}
	}
}
