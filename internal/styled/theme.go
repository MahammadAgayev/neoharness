package styled

import (
	"fmt"
	"os"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/render"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// rgb256 is a theme color with its xterm-256 fallback. tcell's own nearest
// match puts Love, Gold and Rose all near pink-orange, so error, waiting and
// another session's words look alike; the fallbacks keep them apart and each
// at its contrast.
type rgb256 struct {
	rgb   int32
	cterm int
}

// Rose Pine Moon. https://rosepinetheme.com/palette
// Text, Subtle, Muted and Pine are brighter than the palette's, the values
// the desktop app computed (desktop/src/renderer/lib/themes.ts at the tag
// desktop-last), so every level reads at its contrast: text 13:1, subtle 7:1, muted 5:1.
var (
	rpText    = rgb256{0xebe9f8, 255}
	rpSubtle  = rgb256{0xafacc2, 145}
	rpMuted   = rgb256{0x9491a9, 246}
	rpLove    = rgb256{0xeb6f92, 204}
	rpGold    = rgb256{0xf6c177, 179}
	rpRose    = rgb256{0xea9a97, 181}
	rpPine    = rgb256{0x559cb9, 74}
	rpFoam    = rgb256{0x9ccfd8, 116}
	rpIris    = rgb256{0xc4a7e7, 183}
	rpHLLow   = rgb256{0x2a283e, 236}
	rpHLMed   = rgb256{0x44415a, 238}
	rpOverlay = rgb256{0x393552, 237}
	rpBase    = rgb256{0x232136, 235}
	// rpGold at 20% over rpBase, as the Rose Pine Neovim theme blends Search.
	rpGoldLow = rgb256{0x4d4143, 94}
)

func (c rgb256) in(truecolor bool) tcell.Color {
	if truecolor {
		return tcell.NewHexColor(c.rgb)
	}
	return tcell.PaletteColor(c.cterm)
}

// Theme maps a role to a style; the roles have the app's names (fg, fg-2,
// fg-3, accent, wait, alert, run, done, peer). Background is never set
// except on the cursor line, the status lines, the visual selection and
// search matches, so a transparent terminal stays transparent.
type Theme struct {
	PromptMarker          string
	Base, Fg, Fg2, Fg3    tcell.Style
	Accent, Wait, Alert   tcell.Style
	Run, Done, Peer       tcell.Style
	CursorLine, Selection tcell.Style
	// StatusLine is the bar at the foot of the pane with focus,
	// StatusLineNC of the others, as in Vim.
	StatusLine, StatusLineNC tcell.Style
	Search, CurSearch        tcell.Style
	Separator                tcell.Style
	Bold, Italic, Code       tcell.Style
	// DiffAdd and DiffDelete are added and removed lines, DiffText the
	// words that changed in an added line, as in Vim.
	DiffAdd, DiffDelete, DiffText tcell.Style
	NoColor                       bool
	// TrueColor is false on a 256-color terminal; colors then come from the
	// cterm values.
	TrueColor bool
	// Markdown draws documents; nil shows their source.
	Markdown *render.Renderer
}

// NewTheme takes the terminal's color count, tcell's Screen.Colors.
func NewTheme(colors int) *Theme {
	base := tcell.StyleDefault
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return &Theme{
			Base: base, Fg: base, Fg2: base, Fg3: base.Dim(true),
			Accent: base.Bold(true), Peer: base, Run: base.Bold(true), Wait: base.Bold(true),
			Done: base, Alert: base.Bold(true),
			CursorLine: base.Reverse(true), Selection: base.Reverse(true),
			StatusLine: base.Reverse(true), StatusLineNC: base.Underline(true),
			Search: base.Reverse(true), CurSearch: base.Reverse(true),
			Separator: base.Dim(true),
			Bold:      base.Bold(true), Italic: base.Italic(true), Code: base,
			DiffAdd: base, DiffDelete: base.Dim(true), DiffText: base.Underline(true),
			NoColor: true,
		}
	}
	tc := colors >= 1<<24
	fg := func(c rgb256) tcell.Style { return base.Foreground(c.in(tc)) }
	return &Theme{
		Base:         base,
		Fg:           fg(rpText),
		Fg2:          fg(rpSubtle),
		Fg3:          fg(rpMuted),
		Accent:       fg(rpIris),
		Wait:         fg(rpGold),
		Alert:        fg(rpLove),
		Run:          fg(rpFoam),
		Done:         fg(rpPine),
		Peer:         fg(rpRose),
		CursorLine:   base.Background(rpHLLow.in(tc)),
		Selection:    base.Background(rpHLMed.in(tc)),
		StatusLine:   base.Background(rpOverlay.in(tc)),
		StatusLineNC: base.Background(rpHLLow.in(tc)),
		Search:       base.Background(rpGoldLow.in(tc)),
		CurSearch:    base.Background(rpGold.in(tc)).Foreground(rpBase.in(tc)),
		Separator:    fg(rpOverlay),
		Bold:         fg(rpText).Bold(true),
		Italic:       fg(rpText).Italic(true),
		Code:         fg(rpRose),
		DiffAdd:      fg(rpFoam),
		DiffDelete:   fg(rpRose),
		DiffText:     fg(rpFoam).Underline(true),
		TrueColor:    tc,
	}
}

// Link uses a dotted underline that stays quieter than the text.
func (t *Theme) Link() tcell.Style {
	return t.Run.Underline(tcell.UnderlineStyleDotted, Foreground(t.Run))
}

func Foreground(st tcell.Style) tcell.Color {
	fg, _, _ := st.Decompose()
	return fg
}

// Overlay applies a background (cursor line, selection) on top of a style
// without losing its foreground.
func Overlay(st, bg tcell.Style) tcell.Style {
	_, b, attrs := bg.Decompose()
	if attrs&tcell.AttrReverse != 0 {
		return st.Reverse(true)
	}
	return st.Background(b)
}

// StateGlyph is the one-character state marker used everywhere.
func StateGlyph(s protocol.State) string {
	switch s {
	case protocol.StateFailed:
		return "✗"
	case protocol.StateRunning:
		return "●"
	case protocol.StateWaiting:
		return "◆"
	case protocol.StateResolved:
		return "✓"
	case protocol.StateBackground:
		return "◌"
	}
	return "○"
}

func (t *Theme) State(s protocol.State) tcell.Style {
	switch s {
	case protocol.StateFailed:
		return t.Alert
	case protocol.StateRunning, protocol.StateBackground:
		return t.Run
	case protocol.StateWaiting:
		return t.Wait
	case protocol.StateResolved:
		return t.Done
	}
	return t.Fg3
}

func StateLabel(s protocol.State) string {
	switch s {
	case protocol.StateWaiting:
		return "waiting"
	case "":
		return "idle"
	}
	return string(s)
}

// ViewLabel is a session's state in words; background work says how much
// runs.
func ViewLabel(v protocol.SessionView) string {
	if v.State == protocol.StateBackground && v.Background > 0 {
		switch {
		case len(v.Subagents) == 1 && v.Background == 1:
			return "1 subagent"
		case len(v.Subagents) >= v.Background:
			return fmt.Sprintf("%d subagents", len(v.Subagents))
		}
		return fmt.Sprintf("%d in background", v.Background)
	}
	return StateLabel(v.State)
}

var Spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const promptMark = "▎ "

func (th *Theme) Marker() string {
	if th.PromptMarker != "" {
		return th.PromptMarker
	}
	return promptMark
}
