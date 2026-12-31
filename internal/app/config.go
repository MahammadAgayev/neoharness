package app

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/editor"
)

// reloadConfig is :reload. The server loads Lua first; its update then
// reloads every TUI, this one too.
func (a *App) reloadConfig() {
	if client, ok := a.srv.Client.(interface{ Reload() error }); ok {
		go func() { a.s.Post(evReload{client.Reload()}) }()
		return
	}
	a.loadPlugins(true)
}

type evReload struct{ err error }

func (evReload) When() time.Time { return time.Now() }

// opt is a neoharness.o option, nil when it is not set.
func (a *App) opt(name string) any {
	if value, ok := a.plugins.liveOptions[name]; ok {
		return value
	}
	return a.plugins.Options[name]
}

// option is a neoharness.o option that is on or off.
func (a *App) option(name string) bool { return truthy(a.opt(name)) }

// truthy is Lua's: nil and false are not.
func truthy(v any) bool { return v != nil && v != false }

func (a *App) useTurnLayout() bool { return a.opt("chat_layout") == "turns" }

// leader is neoharness.o.leader as a key name, <Space> when it is not set.
func (a *App) leader() string {
	s, _ := a.opt("leader").(string)
	return editor.LeaderKey(s)
}

func (a *App) highlight(group string) *tcell.Style {
	if group == "" {
		return nil
	}
	if style, ok := a.highlights[group]; ok {
		return &style
	}
	if style, ok := a.plugins.highlights[group]; ok {
		return &style
	}
	return a.themeHighlight(group)
}

func (a *App) themeHighlight(group string) *tcell.Style {
	th := a.th
	groups := map[string]*tcell.Style{
		"Fg": &th.Fg, "Fg2": &th.Fg2, "Fg3": &th.Fg3,
		"Accent": &th.Accent, "Wait": &th.Wait, "Alert": &th.Alert,
		"Run": &th.Run, "Done": &th.Done, "Peer": &th.Peer,
		"CursorLine": &th.CursorLine, "Selection": &th.Selection,
		"StatusLine": &th.StatusLine, "StatusLineNC": &th.StatusLineNC,
		"Search": &th.Search, "CurSearch": &th.CurSearch,
		"Separator": &th.Separator, "Code": &th.Code,
		"DiffAdd": &th.DiffAdd, "DiffDelete": &th.DiffDelete, "DiffText": &th.DiffText,
	}
	return groups[group]
}

// setHighlight is neoharness.hl: it sets a theme color.
func (a *App) setHighlight(group string, opts map[string]any) error {
	if group == "" {
		return errors.New("a highlight group needs a name")
	}
	// NO_COLOR asks for no colors, from any config.
	if a.th.NoColor {
		return nil
	}
	style, err := highlightStyle(group, opts, a.th.TrueColor)
	if err != nil {
		return err
	}
	if st := a.themeHighlight(group); st != nil {
		*st = style
	} else {
		if a.highlights == nil {
			a.highlights = make(map[string]tcell.Style)
		}
		a.highlights[group] = style
	}
	return nil
}

func highlightStyle(group string, opts map[string]any, trueColor bool) (tcell.Style, error) {
	out := tcell.StyleDefault
	for _, key := range []string{"fg", "bg"} {
		color := tcell.ColorDefault
		if v, ok := opts["cterm"+key].(float64); ok && !trueColor {
			color = tcell.PaletteColor(int(v))
		} else if v, ok := opts[key].(string); ok {
			color = tcell.GetColor(v)
			if color == tcell.ColorDefault && !strings.EqualFold(v, "default") {
				return out, fmt.Errorf("%s: no color %q", group, v)
			}
		} else {
			continue
		}
		if key == "fg" {
			out = out.Foreground(color)
		} else {
			out = out.Background(color)
		}
	}
	out = out.Bold(truthy(opts["bold"])).Italic(truthy(opts["italic"])).Underline(truthy(opts["underline"]))
	if truthy(opts["strike"]) {
		out = out.StrikeThrough(true)
	}
	return out, nil
}
