package app

import (
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/styled"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

type trueColorScreen struct{ tcell.SimulationScreen }

func (trueColorScreen) Colors() int { return 1 << 24 }

func TestDefaultsLuaColorsAreTheThemeInTrueAnd256Colors(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []tcell.Screen{sim, trueColorScreen{sim}} {
		a := newApp(tui.New(s), newFake())
		th := styled.NewTheme(s.Colors())
		for name, pair := range map[string][2]tcell.Style{
			"Fg": {a.th.Fg, th.Fg}, "Fg2": {a.th.Fg2, th.Fg2}, "Fg3": {a.th.Fg3, th.Fg3},
			"Accent": {a.th.Accent, th.Accent}, "Wait": {a.th.Wait, th.Wait}, "Alert": {a.th.Alert, th.Alert},
			"Run": {a.th.Run, th.Run}, "Done": {a.th.Done, th.Done}, "Peer": {a.th.Peer, th.Peer},
			"Code": {a.th.Code, th.Code}, "Separator": {a.th.Separator, th.Separator},
			"CursorLine": {a.th.CursorLine, th.CursorLine}, "Selection": {a.th.Selection, th.Selection},
			"Search": {a.th.Search, th.Search}, "CurSearch": {a.th.CurSearch, th.CurSearch},
		} {
			if pair[0] != pair[1] {
				t.Errorf("%d colors: defaults.lua's %s is not the theme's", s.Colors(), name)
			}
		}
	}
}
