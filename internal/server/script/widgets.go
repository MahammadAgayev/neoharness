package script

import (
	"fmt"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	lua "github.com/yuin/gopher-lua"
)

// renderLimit is how long one widget may take to render.
const renderLimit = 20 * time.Millisecond

type luaWidget struct {
	protocol.Widget
	order  int
	render *lua.LFunction
}

type sessionKey struct{ project, session string }

func validCommand(name string) bool {
	return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}

// luaWidget is neoharness.ui.widget{ place, render, order, fold, on_open, on_close }.
func (e *Engine) luaWidget(l *lua.LState) int {
	spec := l.CheckTable(1)
	place := optionString(spec, "place")
	render, ok := spec.RawGetString("render").(*lua.LFunction)
	if e.plugins.name == "" || !ok {
		l.RaiseError("ui.widget needs a place and a render function at plugin startup")
	}
	switch place {
	case "above_prompt", "session_row", "statusline":
	case "view":
		command := optionString(spec, "command")
		if !validCommand(command) {
			l.RaiseError("a view needs a command name")
		}
		place = "view:" + command
		e.ui.Views[command] = optionString(spec, "title")
	default:
		l.RaiseError("unknown widget place %q", place)
	}
	w := luaWidget{Widget: protocol.Widget{ID: fmt.Sprintf("%s.widget.%d", e.plugins.name, len(e.widgets)+1), Plugin: e.plugins.name,
		Place: place, Fold: lua.LVAsBool(spec.RawGetString("fold"))}, order: 50, render: render}
	if n, ok := spec.RawGetString("order").(lua.LNumber); ok {
		w.order = int(n)
	}
	w.Open = e.callback(w.ID+".open", spec.RawGetString("on_open"))
	w.Close = e.callback(w.ID+".close", spec.RawGetString("on_close"))
	e.widgets = append(e.widgets, w)
	return 0
}

// callback names a function of the plugin that loads now, so a TUI can call
// it as an action. Lists of actions leave it out.
func (e *Engine) callback(name string, v lua.LValue) string {
	fn, ok := v.(*lua.LFunction)
	if !ok {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.actions[name] = luaAction{Action: protocol.Action{Name: name, Where: "server", Plugin: e.plugins.name}, fn: fn, plugin: e.plugins.name, hidden: true}
	return name
}

// redraw renders a session's widgets soon, from its new view if there is
// one. Many calls before then render once.
func (e *Engine) redraw(k sessionKey, view *protocol.SessionView) {
	e.drawMu.Lock()
	queued := e.stale[k]
	e.stale[k] = true
	if view != nil {
		e.views[k] = *view
	}
	e.drawMu.Unlock()
	if !queued {
		e.later(func() { e.drawWidgets(k) })
	}
}

func (e *Engine) forget(k sessionKey) {
	e.drawMu.Lock()
	defer e.drawMu.Unlock()
	delete(e.views, k)
}

func (e *Engine) drawWidgets(k sessionKey) {
	e.drawMu.Lock()
	delete(e.stale, k)
	view, ok := e.views[k]
	e.drawMu.Unlock()
	if !ok {
		return
	}
	view.Widgets = nil
	var out []protocol.Widget
	for _, w := range e.widgets {
		drawn := w.Widget
		err := e.runFor(renderLimit, func() (err error) {
			drawn.Rows, drawn.Right, err = e.renderWidget(w, k, view)
			return err
		})
		if err != nil {
			text := fmt.Sprintf("plugin %s: %v", w.Plugin, err)
			if !e.reported[text] {
				e.reported[text] = true
				if e.ctx.Err() == nil {
					e.log.Error("plugin widget failed", "plugin", w.Plugin, "project", k.project, "session", k.session, "error", err)
				}
				e.h.PluginNotice(k.project, text)
			}
		} else if len(drawn.Rows)+len(drawn.Right) > 0 {
			out = append(out, drawn)
		}
	}
	e.h.SetWidgets(k.project, k.session, out)
}

func (e *Engine) renderWidget(w luaWidget, k sessionKey, view protocol.SessionView) (rows [][]protocol.WidgetSpan, right []protocol.WidgetSpan, err error) {
	l := e.L
	ctx := l.NewTable()
	ctx.RawSetString("project", lua.LString(k.project))
	ctx.RawSetString("data_dir", lua.LString(store.DataDir(k.project)))
	ctx.RawSetString("session", lua.LString(k.session))
	if view.Turn != "" {
		ctx.RawSetString("turn", lua.LString(view.Turn))
	}
	v := luaapi.ViaJSON(l, view)
	luaapi.SessionFields(v)
	ctx.RawSetString("view", v)
	state := luaapi.ViaJSON(l, view.Plugins[w.Plugin])
	if state == lua.LNil {
		state = l.NewTable()
	}
	ctx.RawSetString("state", state)

	e.reading = true
	defer func() { e.reading = false }()
	call := pluginCall{PluginTarget: protocol.PluginTarget{Project: k.project, Session: k.session, Turn: view.Turn}, name: w.Plugin, origin: "render"}
	err = e.withPlugin(call, func() error {
		if err := l.CallByParam(lua.P{Fn: w.render, NRet: 1, Protect: true}, ctx); err != nil {
			return err
		}
		t, ok := l.Get(-1).(*lua.LTable)
		l.Pop(1)
		if !ok {
			return nil
		}
		switch {
		case w.Place == "statusline":
			rows, right = [][]protocol.WidgetSpan{widgetRow(t.RawGetString("left"))}, widgetRow(t.RawGetString("right"))
		case w.Place == "session_row":
			rows = append(rows, widgetRow(t))
		default:
			most := 20
			if strings.HasPrefix(w.Place, "view:") {
				most = 200
			}
			for i := 1; i <= min(most, t.Len()); i++ {
				rows = append(rows, widgetRow(t.RawGetInt(i)))
			}
		}
		return nil
	})
	return rows, right, err
}

// widgetRow reads a row: strings and { text, hl, hl_nc, bold, field, rank } tables.
func widgetRow(value lua.LValue) []protocol.WidgetSpan {
	row, ok := value.(*lua.LTable)
	if !ok {
		return nil
	}
	var out []protocol.WidgetSpan
	for i := 1; i <= min(64, row.Len()); i++ {
		var span protocol.WidgetSpan
		switch v := row.RawGetInt(i).(type) {
		case lua.LString:
			span.Text = string(v)
		case *lua.LTable:
			span = protocol.WidgetSpan{Text: optionString(v, "text"), HL: optionString(v, "hl"), HLNC: optionString(v, "hl_nc"), Field: optionString(v, "field"), Bold: lua.LVAsBool(v.RawGetString("bold"))}
			if n, ok := v.RawGetString("rank").(lua.LNumber); ok {
				span.Rank = int(n)
			}
		}
		span.Text = strings.ToValidUTF8(span.Text[:min(2048, len(span.Text))], "")
		span.Text = strings.Map(func(r rune) rune {
			if r < 32 || r >= 127 && r < 160 {
				return ' '
			}
			return r
		}, span.Text)
		out = append(out, span)
	}
	return out
}

// UI is what init.lua and the plugins add to a TUI: the binds, colors, options
// and commands it recorded, and the plugins' commands and views.
func (e *Engine) UI() protocol.PluginUI {
	ui := e.ui
	e.mu.Lock()
	defer e.mu.Unlock()
	ui.Renderers = e.plugins.renderers
	e.rec.Apply(&ui, func(name string) bool { _, ok := e.actions[name]; return ok })
	return ui
}
