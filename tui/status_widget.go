package tui

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func (a *App) pluginStatusLine(area Rect, view model.SessionView, focused bool, bar tcell.Style) bool {
	frame := a.pluginFrame("statusline", view, area.W, focused)
	if len(frame.widgets) == 0 {
		return false
	}
	var left, right []pluginSpan
	for _, part := range frame.widgets {
		left = append(left, part.rows[0]...)
		right = append(right, part.rows[1]...)
	}
	leftLine := a.pluginLine(left, false)
	if len(leftLine.Spans) == 0 {
		leftLine.Spans = []Span{{view.Name, a.th.Fg2}}
	}
	leftBlock := textBlock{rows: []Line{onStatusBar(leftLine, bar)}}
	leftWidth := leftBlock.measure(widgetSize{area.W, 1}).w
	spans, rightWidth := fitStatus(a.pluginLine(right, true), area.W-leftWidth-1)
	rightBlock := textBlock{rows: []Line{onStatusBar(Line{Spans: spans}, bar)}}
	rightArea := Rect{area.X + area.W - rightWidth, area.Y, rightWidth, 1}
	node := renderNode{bounds: area, children: []renderNode{leftBlock.layout(area), rightBlock.layout(rightArea)}}
	node.draw(viewport{a.s, area})
	return true
}

func onStatusBar(line Line, bar tcell.Style) Line {
	for i := range line.Spans {
		line.Spans[i].Style = overlay(line.Spans[i].Style, bar)
	}
	return line
}

func fitStatus(row Line, room int) ([]Span, int) {
	type part struct {
		span Span
		rank int
	}
	parts := make([]part, len(row.Spans))
	for i, span := range row.Spans {
		parts[i] = part{span, row.Ranks[i]}
	}
	for len(parts) > 0 {
		spans := make([]Span, 0, len(parts))
		cells, lowest := 0, 0
		for i, p := range parts {
			if i == 0 {
				p.span.Text = strings.TrimPrefix(p.span.Text, " · ")
			}
			cells += width(p.span.Text)
			spans = append(spans, p.span)
			if p.rank > 0 && (lowest == 0 || p.rank < lowest) {
				lowest = p.rank
			}
		}
		if cells <= room {
			return spans, cells
		}
		if lowest == 0 {
			break
		}
		parts = slices.DeleteFunc(parts, func(p part) bool { return p.rank == lowest })
	}
	return nil, 0
}
