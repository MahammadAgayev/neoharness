package tui

import (
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func (a *App) askProgress(name string) {
	if name == "" {
		a.notify("open a session or name one: :progress <session>", a.th.Fg3)
		return
	}
	if !a.knownSession(name) {
		return
	}
	c, ws := a.c, a.workspace
	a.notify("asking "+name+" for progress…", a.th.Fg3)
	go func() {
		value, err := c.RefreshProgress(ws, name)
		if err != nil {
			a.s.PostEventWait(evNotice{workspace: ws, text: err.Error()})
		} else if value != nil {
			text := fmt.Sprintf("%s · ~%d%% · %s", name, value.Percent, value.Left)
			a.s.PostEventWait(evNotice{workspace: ws, text: text})
		}
	}()
}

type progressSummary model.Progress

func progressSummaryFor(v model.SessionView) taskSummary {
	if v.Progress == nil {
		return nil
	}
	return (*progressSummary)(v.Progress)
}

func (p *progressSummary) spans(w int, count, current string, th *Theme) []Span {
	if w < 4 {
		return nil
	}
	ink := th.Fg2
	left := p.Left
	if p.Stale {
		ink = th.Fg3
		if current != "" {
			left = current
		}
	}
	const cells = 7
	meter := fmt.Sprintf("%4s", fmt.Sprintf("~%d%%", p.Percent))
	room := w - width(meter)
	if count != "" {
		room -= width(count) + 3
		if room < 0 {
			return []Span{{truncate(count, w), th.Fg3}}
		}
	}
	var spans []Span
	if room >= cells+1 {
		filled := min(cells-1, (min(99, max(0, p.Percent))*cells+50)/100)
		spans = append(spans, Span{strings.Repeat("▰", filled), ink},
			Span{strings.Repeat("▱", cells-filled) + " ", th.Fg3})
		room -= cells + 1
	}
	spans = append(spans, Span{meter, ink})
	if count != "" {
		spans = append(spans, Span{" · " + count, th.Fg3})
	}
	if left != "" && room > 4 {
		spans = append(spans, Span{" · " + truncate(left, room-3), ink})
	}
	return spans
}
