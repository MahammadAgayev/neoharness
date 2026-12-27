package tui

import (
	"slices"
	"strings"
)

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
