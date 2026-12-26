package tui

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/api/model"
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

// todoProgress is a session's todo list on its row of the sessions list: the
// count and the item in hand.
func todoProgress(todos []model.Todo, th *Theme) []Span {
	done, cur := todoSummary(todos)
	count := fmt.Sprintf("%d/%d", done, len(todos))
	if cur == "" {
		return []Span{{count + " done", th.Fg3}}
	}
	return []Span{{count + " · ", th.Fg3}, {cur, th.Fg2}}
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
	done := 0
	var out []Line
	for _, t := range todos {
		mark, ms, ts := "○ ", th.Fg, th.Fg
		switch t.State {
		case model.TodoDone:
			mark, ms, ts = "✓ ", th.Fg3, th.Fg3.StrikeThrough(true)
			done++
		case model.TodoActive:
			mark, ms = "● ", th.Run
		}
		out = append(out, Line{Prefix: in, Spans: []Span{{mark, ms}, {t.Text, ts}}})
	}
	return append(out, Line{}, Line{Prefix: in, Spans: []Span{{fmt.Sprintf("%d of %d done", done, len(todos)), th.Fg2}}})
}
