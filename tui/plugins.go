package tui

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/gdamore/tcell/v2"
	lua "github.com/yuin/gopher-lua"
)

type luaWidget struct {
	id            int
	place, plugin string
	order         int
	render        *lua.LFunction
	fold          bool
	onOpen        *lua.LFunction
	onClose       *lua.LFunction
}

type pluginFrameKey struct {
	place, project, session string
	width                   int
	focused                 bool
}

type pluginFrameRequest struct {
	key      pluginFrameKey
	view     model.SessionView
	expanded map[int]bool
	revision uint64
	status   pluginStatus
}

type pluginStatus struct {
	state, glyph, elapsed, wake string
	warn                        int
}

type pluginSpan struct {
	text, highlight string
	rank            int
}
type pluginRows [][]pluginSpan

type luaWidgetFrame struct {
	id          int
	rows        pluginRows
	open, close bool
}

type evPluginFrame struct {
	worker       *uiPlugins
	request      pluginFrameRequest
	widgets      []luaWidgetFrame
	err          error
	views        map[string]string
	commands     map[string]string
	highlights   map[string]tcell.Style
	binds        []pluginBinding
	action       pluginJob
	title        string
	redraw       bool
	notice       string
	prompt       *pluginPrompt
	promptClosed *pluginPrompt
	cmd          string
	requestUI    *pluginUICall
	actions      map[string]model.Action
}

func (evPluginFrame) When() time.Time { return time.Now() }

type uiPlugins struct {
	generation uint64
	ctx        context.Context
	close      context.CancelFunc
	requests   chan pluginFrameRequest
	jobs       chan pluginJob
	frames     map[pluginFrameKey]evPluginFrame
	pending    map[pluginFrameKey]bool
	views      map[string]string
	commands   map[string]string
	expanded   map[pluginFrameKey]map[int]bool
	reported   map[string]bool
	highlights map[string]tcell.Style
	binds      []mapOp
	revision   uint64
	actions    map[string]model.Action
	turns      map[string]pluginTurn
}

func (a *App) startPlugins(selection *luaapi.Plugins) {
	if a.picker != nil && a.picker.plugin != nil {
		a.closePicker()
	}
	if selection.Empty() {
		if a.plugins != nil {
			a.plugins.close()
			a.plugins = nil
			a.buildMaps()
		}
		return
	}
	l := lua.NewState()
	plugins, err := selection.Transfer(l)
	if err != nil {
		l.Close()
		a.notify(err.Error(), a.th.Alert)
		return
	}
	p := &uiPlugins{requests: make(chan pluginFrameRequest, 32), jobs: make(chan pluginJob, 64), frames: map[pluginFrameKey]evPluginFrame{},
		pending: map[pluginFrameKey]bool{}, expanded: map[pluginFrameKey]map[int]bool{}, reported: map[string]bool{},
		generation: a.nextWidgetGeneration(), turns: map[string]pluginTurn{}}
	p.ctx, p.close = context.WithCancel(context.Background())
	for _, view := range a.sessions {
		p.trackTurn(view)
	}
	if a.plugins != nil {
		a.plugins.close()
	}
	a.plugins = p
	screen := a.s
	post := func(frame evPluginFrame) {
		frame.worker = p
		screen.PostEventWait(frame)
	}
	d, _ := a.c.(doer)
	go p.run(l, plugins, post, a.th.TrueColor, a.th.NoColor, d)
}

func (p *uiPlugins) run(l *lua.LState, plugins *luaapi.Plugins, post func(evPluginFrame), trueColor, noColor bool, d doer) {
	defer l.Close()
	var widgets []luaWidget
	views := map[string]string{}
	commands := map[string]string{}
	highlights := map[string]tcell.Style{}
	ui := pluginUI{widgets: &widgets, commands: commands, plugins: plugins, post: post,
		ctx: p.ctx, client: d, jobs: p.jobs, resume: make(chan *uiWait)}
	run := ui.api()
	run["hl"] = func(l *lua.LState) int {
		if plugins.Name() == "" {
			l.RaiseError("hl must run at plugin startup")
		}
		name, opts := l.CheckString(1), l.CheckTable(2)
		if !noColor {
			style, err := highlightStyle(name, opts, trueColor)
			if err != nil {
				l.RaiseError("%v", err)
			}
			highlights[name] = style
		}
		return 0
	}
	run["ui.widget"] = func(l *lua.LState) int {
		spec := l.CheckTable(1)
		place := lua.LVAsString(spec.RawGetString("place"))
		render, ok := spec.RawGetString("render").(*lua.LFunction)
		name := plugins.Name()
		if name == "" || !ok {
			l.RaiseError("ui.widget needs a place and a render function at plugin startup")
			return 0
		}
		switch place {
		case "above_prompt", "session_row", "statusline":
		case "view":
			command := lua.LVAsString(spec.RawGetString("command"))
			if command == "" || strings.Trim(command, "abcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
				l.RaiseError("a view needs a command name")
				return 0
			}
			place = "view:" + command
			views[command] = lua.LVAsString(spec.RawGetString("title"))
		default:
			l.RaiseError("unknown widget place %q", place)
			return 0
		}
		order := 50
		if n, ok := spec.RawGetString("order").(lua.LNumber); ok {
			order = int(n)
		}
		open, _ := spec.RawGetString("on_open").(*lua.LFunction)
		close, _ := spec.RawGetString("on_close").(*lua.LFunction)
		widgets = append(widgets, luaWidget{id: len(widgets) + 1, place: place, plugin: name, order: order, render: render,
			fold: lua.LVAsBool(spec.RawGetString("fold")), onOpen: open, onClose: close})
		return 0
	}
	luaapi.Table(l, run, func(string) lua.LGFunction { return luaapi.Noop }, nil)
	call := func(limit time.Duration, run func() error) error {
		ctx, cancel := context.WithTimeout(p.ctx, limit)
		defer cancel()
		l.SetContext(ctx)
		defer l.RemoveContext()
		return run()
	}
	if err := plugins.Load(func(run func() error) error { return call(time.Second, run) }); err != nil {
		post(evPluginFrame{err: err})
	}
	post(evPluginFrame{views: views, commands: commands, highlights: highlights, binds: ui.binds, actions: ui.actionSpecs})
	slices.SortStableFunc(widgets, func(a, b luaWidget) int {
		return a.order - b.order
	})
	for {
		select {
		case <-p.ctx.Done():
			for ui.running > 0 {
				(<-ui.resume).resume()
			}
			return
		case w := <-ui.resume:
			w.resume()
		case job := <-p.jobs:
			ui.run(l, job)
		case req := <-p.requests:
			frame := evPluginFrame{request: req}
			for _, part := range widgets {
				if part.place != req.key.place {
					continue
				}
				rows, err := renderLuaWidget(l, call, part, req)
				if err != nil {
					frame.err = fmt.Errorf("plugin %s: %w", part.plugin, err)
				} else if len(rows) != 0 {
					frame.widgets = append(frame.widgets, luaWidgetFrame{
						id: part.id, rows: rows, open: part.fold || part.onOpen != nil, close: part.onClose != nil,
					})
				}
			}
			post(frame)
		}
	}
}

func pluginContext(l *lua.LState, plugin string, req pluginFrameRequest) lua.LValue {
	ctx := luaapi.ViaJSON(l, map[string]any{
		"project": req.key.project, "session": req.key.session, "width": req.key.width, "focused": req.key.focused, "view": req.view,
		"expanded": false, "turn": req.view.Turn,
		"state_label": req.status.state, "glyph": req.status.glyph, "elapsed": req.status.elapsed,
		"wake": req.status.wake, "context_warn": req.status.warn,
	})
	state := luaapi.ViaJSON(l, req.view.Plugins[plugin])
	if state == lua.LNil {
		state = l.NewTable()
	}
	l.SetField(ctx, "state", state)
	luaapi.SessionFields(l.GetField(ctx, "view"))
	if req.key.session == "" {
		l.SetField(ctx, "session", lua.LNil)
	}
	if req.view.Turn == "" {
		l.SetField(ctx, "turn", lua.LNil)
	}
	return ctx
}

func renderLuaWidget(l *lua.LState, call func(time.Duration, func() error) error, part luaWidget, req pluginFrameRequest) (rows pluginRows, err error) {
	ctx := pluginContext(l, part.plugin, req)
	l.SetField(ctx, "expanded", lua.LBool(req.expanded[part.id]))
	err = call(20*time.Millisecond, func() error {
		if err := l.CallByParam(lua.P{Fn: part.render, NRet: 1, Protect: true}, ctx); err != nil {
			return err
		}
		value := l.Get(-1)
		l.Pop(1)
		t, ok := value.(*lua.LTable)
		if !ok {
			return nil
		}
		if part.place == "above_prompt" || strings.HasPrefix(part.place, "view:") {
			for i := 1; i <= min(20, t.Len()); i++ {
				rows = append(rows, readPluginRow(t.RawGetInt(i)))
			}
		} else if part.place == "statusline" {
			rows = append(rows, readPluginRow(t.RawGetString("left")), readPluginRow(t.RawGetString("right")))
		} else {
			rows = append(rows, readPluginRow(t))
		}
		return nil
	})
	return rows, err
}

func readPluginRow(value lua.LValue) []pluginSpan {
	row, ok := value.(*lua.LTable)
	if !ok {
		return nil
	}
	var out []pluginSpan
	for i := 1; i <= min(64, row.Len()); i++ {
		var span pluginSpan
		switch v := row.RawGetInt(i).(type) {
		case lua.LString:
			span.text = string(v)
		case *lua.LTable:
			span.text = lua.LVAsString(v.RawGetString("text"))
			span.highlight = lua.LVAsString(v.RawGetString("hl"))
			if n, ok := v.RawGetString("rank").(lua.LNumber); ok {
				span.rank = int(n)
			}
		}
		span.text = strings.Map(func(r rune) rune {
			if r < 32 || r >= 127 && r < 160 {
				return ' '
			}
			return r
		}, span.text[:min(2048, len(span.text))])
		out = append(out, span)
	}
	return out
}

func (a *App) receivePluginFrame(frame evPluginFrame) {
	p := a.plugins
	if p == nil || frame.worker != p {
		return
	}
	if frame.err != nil {
		text := frame.err.Error()
		if !p.reported[text] {
			p.reported[text] = true
			a.notify(text, a.th.Alert)
		}
	}
	if frame.views != nil {
		p.views = frame.views
	}
	if frame.commands != nil {
		p.commands = frame.commands
	}
	if frame.highlights != nil {
		p.highlights = frame.highlights
	}
	a.receivePluginUI(frame)
	if key := frame.request.key; key.place != "" {
		delete(p.pending, key)
		if len(p.frames) >= 512 {
			clear(p.frames)
		}
		p.frames[key] = frame
		if b := a.bufs[chatName(key.project, key.session)]; b != nil {
			b.dirty = true
		}
		a.dirty = true
	}
}

func (a *App) openPluginView(command, session string) bool {
	if a.plugins == nil {
		return false
	}
	title, ok := a.plugins.views[command]
	if !ok {
		return false
	}
	a.showPluginView(command, title, session)
	return true
}

func (a *App) showPluginView(command, title, session string) {
	if session == "" {
		session = a.lastSession()
	}
	if !a.knownSession(session) {
		return
	}
	name := "neoharness://" + a.workspace + "/plugin/" + command + "/" + session
	b := a.bufs[name]
	if b == nil {
		b = newBuffer(name, KindPlugin)
		b.Workspace, b.Session = a.workspace, session
		b.pluginView, b.pluginTitle = command, title
		a.bufs[name] = b
	}
	a.cur.show(b)
	a.cur.Follow = false
}

func (a *App) renderPluginView(w *Window, focused bool) {
	b := w.Buf
	if b.Kind != KindPlugin {
		return
	}
	width := a.textWidth(w)
	rows := a.pluginWidgets("view:"+b.pluginView, a.sessions[b.Session], width, focused).lines(width)
	if !reflect.DeepEqual(rows, b.lines) {
		b.SetLines(rows)
	}
}

func (a *App) togglePluginFold(w *Window) bool {
	actions := a.line(w).widget
	return actions != nil && a.dispatchWidgetAction(actions.open)
}

func (a *App) pluginFrame(place string, v model.SessionView, w int, focused bool) evPluginFrame {
	p := a.plugins
	if p == nil || v.Name == "" || w < 1 {
		return evPluginFrame{}
	}
	k := pluginFrameKey{place, v.Workspace, v.Name, w, focused}
	var status pluginStatus
	if place == "statusline" {
		warn, _ := a.opt("compactwarn").(lua.LNumber)
		status = pluginStatus{state: viewLabel(v), glyph: a.glyph(v.State), wake: wakeLabel(v), warn: int(warn)}
		if !v.Since.IsZero() && v.State != model.StateIdle {
			status.elapsed = elapsed(a.now().Sub(v.Since))
		}
	}
	expanded := p.expanded[pluginFrameKey{place: place, project: v.Workspace, session: v.Name}]
	current, ok := p.frames[k]
	if !ok || current.request.revision != p.revision || current.request.status != status ||
		!reflect.DeepEqual(current.request.view, v) || !reflect.DeepEqual(current.request.expanded, expanded) {
		if !p.pending[k] {
			select {
			case p.requests <- pluginFrameRequest{key: k, view: v, expanded: expanded, revision: p.revision, status: status}:
				p.pending[k] = true
			default:
			}
		}
		if !reflect.DeepEqual(current.request.view.Plugins, v.Plugins) {
			return evPluginFrame{}
		}
	}
	return current
}

func (a *App) pluginLine(row []pluginSpan, ranked bool) Line {
	var line Line
	for _, span := range row {
		st := a.th.Fg2
		if group := a.highlight(span.highlight); group != nil {
			st = *group
		}
		line.Spans = append(line.Spans, Span{span.text, st})
		if ranked {
			line.Ranks = append(line.Ranks, span.rank)
		}
	}
	return line
}

func (a *App) pluginWidgets(place string, v model.SessionView, width int, focused bool) widgetStack {
	frame := a.pluginFrame(place, v, width, focused)
	var stack widgetStack
	if place == "above_prompt" {
		stack.gap = 1
	}
	for _, part := range frame.widgets {
		var actions *widgetActions
		if place == "above_prompt" && (part.open || part.close) {
			id := widgetID{frame.worker.generation, part.id, v.Workspace, v.Name}
			actions = &widgetActions{}
			if part.open {
				actions.open = widgetActionID{id, widgetOpen}
			}
			if part.close {
				actions.close = widgetActionID{id, widgetClose}
			}
		}
		block := textBlock{wrap: place != "session_row"}
		for _, row := range part.rows {
			line := a.pluginLine(row, false)
			line.widget = actions
			block.rows = append(block.rows, line)
		}
		stack.children = append(stack.children, block)
	}
	return stack
}
