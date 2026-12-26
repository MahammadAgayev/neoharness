package tui

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

const progressRow = "\x00progress"

type evProgress struct {
	workspace, session string
	value              *model.Progress
	err                error
}

func (evProgress) When() time.Time { return time.Now() }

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
		a.s.PostEventWait(evProgress{workspace: ws, session: name, value: value, err: err})
	}()
}

func (a *App) showProgressResult(ev evProgress) {
	if ev.workspace != a.workspace {
		return
	}
	switch {
	case ev.err != nil:
		a.notify(ev.err.Error(), a.th.Fg3)
	case ev.value != nil:
		a.notify(fmt.Sprintf("%s · ~%d%% · %s", ev.session, ev.value.Percent, ev.value.Left), a.th.Fg3)
	}
}

func (a *App) displayProgress(b *Buffer) *model.Progress {
	if a.mode != modeInsert && a.mode != modeCommand {
		p := a.sessions[b.Session].Progress
		if !reflect.DeepEqual(b.progress, p) {
			b.progress, b.dirty = p, true
		}
	}
	return b.progress
}

func progressSpans(p *model.Progress, w int, count string, th *Theme) []Span {
	if p == nil || w < 4 {
		return nil
	}
	ink := th.Fg2
	if p.Stale {
		ink = th.Fg3
	}
	const cells = 7
	label := fmt.Sprintf("%4s", fmt.Sprintf("~%d%%", p.Percent))
	var spans []Span
	countWidth := 0
	if count != "" {
		countWidth = width(count) + 3
		if w < countWidth+4 {
			return []Span{{truncate(count, w), th.Fg3}}
		}
	}
	if w-countWidth >= cells+5 {
		filled := min(cells-1, (min(99, max(0, p.Percent))*cells+50)/100)
		spans = append(spans, Span{strings.Repeat("▰", filled), ink},
			Span{strings.Repeat("▱", cells-filled) + " ", th.Fg3})
		w -= cells + 1
	}
	spans = append(spans, Span{label, ink})
	w -= width(label)
	if count != "" {
		spans = append(spans, Span{" · " + count, th.Fg3})
		w -= countWidth
	}
	if p.Left != "" && w > 4 {
		spans = append(spans, Span{" · " + truncate(p.Left, w-3), ink})
	}
	return spans
}

func progressDetail(p *model.Progress, todo string) *model.Progress {
	if p == nil || !p.Stale || todo == "" {
		return p
	}
	current := *p
	current.Left = todo
	return &current
}
