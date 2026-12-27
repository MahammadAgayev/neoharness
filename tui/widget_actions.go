package tui

import "maps"

type widgetID struct {
	generation       uint64
	index            int
	project, session string
}

type widgetAction uint8

const (
	widgetOpen widgetAction = iota + 1
	widgetClose
	widgetAccept
	widgetCancel
)

type widgetActionID struct {
	owner  widgetID
	action widgetAction
}

type widgetActions struct{ open, close widgetActionID }

func (a *App) nextWidgetGeneration() uint64 {
	a.widgetGeneration++
	return a.widgetGeneration
}

func (a *App) dispatchWidgetAction(id widgetActionID) bool {
	switch id.action {
	case widgetOpen, widgetClose:
		p := a.plugins
		if p == nil || id.owner.generation != p.generation || id.owner.project != a.workspace {
			return false
		}
		view, ok := a.sessions[id.owner.session]
		if !ok {
			return false
		}
		job := pluginJob{kind: "widget", widget: id, view: view}
		if id.action == widgetOpen {
			k := pluginFrameKey{place: "above_prompt", project: view.Workspace, session: view.Name}
			next := maps.Clone(p.expanded[k])
			if next == nil {
				next = make(map[int]bool)
			}
			job.expanded = !next[id.owner.index]
			next[id.owner.index] = job.expanded
			p.expanded[k] = next
			a.dirty = true
		}
		a.pluginJob(job)
		return true
	case widgetAccept, widgetCancel:
		return a.finishPicker(id)
	}
	return false
}
