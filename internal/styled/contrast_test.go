package styled

import (
	"math"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func luminance(c tcell.Color) float64 {
	r, g, b := c.RGB()
	lin := func(v int32) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrast(a, b tcell.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func distance(a, b tcell.Color) float64 {
	ar, ag, ab := a.RGB()
	br, bg, bb := b.RGB()
	return math.Sqrt(float64((ar-br)*(ar-br) + (ag-bg)*(ag-bg) + (ab-bb)*(ab-bb)))
}

func TestThemeRolesReadAtTheirContrastInTrueAnd256Colors(t *testing.T) {
	for _, colors := range []int{1 << 24, 256} {
		th := NewTheme(colors)
		bg := rpBase.in(th.TrueColor)
		for name, want := range map[string]struct {
			st  tcell.Style
			min float64
		}{
			"fg": {th.Fg, 12}, "fg-2": {th.Fg2, 6.5}, "fg-3": {th.Fg3, 4.5},
			"accent": {th.Accent, 4.5}, "wait": {th.Wait, 4.5}, "alert": {th.Alert, 4.5},
			"run": {th.Run, 4.5}, "done": {th.Done, 4.5}, "peer": {th.Peer, 4.5},
		} {
			if got := contrast(Foreground(want.st), bg); got < want.min {
				t.Errorf("%d colors: %s is %.1f:1 on the background, want %.1f:1", colors, name, got, want.min)
			}
		}
		// Error, waiting and another session's words must not look alike.
		// tcell's own 256 match had Love and Rose 40 apart; the palette's
		// true colors are 43 apart.
		far := 40.0
		if !th.TrueColor {
			far = 60
		}
		roles := map[string]tcell.Style{"wait": th.Wait, "alert": th.Alert, "peer": th.Peer, "accent": th.Accent}
		for a, sa := range roles {
			for b, sb := range roles {
				if a < b && distance(Foreground(sa), Foreground(sb)) < far {
					t.Errorf("%d colors: %s and %s are too close", colors, a, b)
				}
			}
		}
	}
}
