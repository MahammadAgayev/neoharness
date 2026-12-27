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

type pluginSlot struct {
	kind, plugin string
	order        int
	render       *lua.LFunction
	fold         bool
	onOpen       *lua.LFunction
	onClose      *lua.LFunction
}

type pluginFrameKey struct {
	slot, project, session string
	width                  int
	focused                bool
}

type pluginFrameRequest struct {
	key      pluginFrameKey
	view     model.SessionView
	expanded map[string]bool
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

type evPluginFrame struct {
	worker     *uiPlugins
	request    pluginFrameRequest
	rows       pluginRows
	err        error
	views      map[string]string
	commands   map[string]string
	folds      map[int]string
	highlights map[string]tcell.Style
	binds      []pluginBinding
	action     pluginJob
	title      string
	redraw     bool
	notice     string
	closable   []string
	prompt     *pluginPrompt
	cmd        string
	requestUI  *pluginUICall
	actions    map[string]model.Action
}

func (evPluginFrame) When() time.Time { return time.Now() }

type uiPlugins struct {
	ctx        context.Context
	close      context.CancelFunc
	requests   chan pluginFrameRequest
	jobs       chan pluginJob
	frames     map[pluginFrameKey]evPluginFrame
	pending    map[pluginFrameKey]bool
	views      map[string]string
	commands   map[string]string
	expanded   map[pluginFrameKey]map[string]bool
	reported   map[string]bool
	highlights map[string]tcell.Style
	binds      []mapOp
	revision   uint64
	actions    map[string]model.Action
}

func (a *App) startPlugins(selection *luaapi.Plugins) {
	if a.picker != nil && a.picker.cancel != nil {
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
		pending: map[pluginFrameKey]bool{}, expanded: map[pluginFrameKey]map[string]bool{}, reported: map[string]bool{}}
	p.ctx, p.close = context.WithCancel(context.Background())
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
	var slots []pluginSlot
	views := map[string]string{}
	commands := map[string]string{}
	highlights := map[string]tcell.Style{}
	ui := pluginUI{slots: &slots, commands: commands, plugins: plugins, post: post,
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
	run["ui.slot"] = func(l *lua.LState) int {
		spec := l.CheckTable(1)
		kind := lua.LVAsString(spec.RawGetString("name"))
		render, ok := spec.RawGetString("render").(*lua.LFunction)
		name := plugins.Name()
		if name == "" || !ok {
			l.RaiseError("ui.slot needs a name and a render function at plugin startup")
			return 0
		}
		switch kind {
		case "above_prompt", "session_row", "statusline":
		case "view":
			command := lua.LVAsString(spec.RawGetString("command"))
			if command == "" || strings.Trim(command, "abcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
				l.RaiseError("a view needs a command name")
				return 0
			}
			kind = "view:" + command
			views[command] = lua.LVAsString(spec.RawGetString("title"))
		default:
			l.RaiseError("unknown slot %q", kind)
			return 0
		}
		order := 50
		if n, ok := spec.RawGetString("order").(lua.LNumber); ok {
			order = int(n)
		}
		open, _ := spec.RawGetString("on_open").(*lua.LFunction)
		close, _ := spec.RawGetString("on_close").(*lua.LFunction)
		slots = append(slots, pluginSlot{kind: kind, plugin: name, order: order, render: render,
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
	slices.SortStableFunc(slots, func(a, b pluginSlot) int {
		return a.order - b.order
	})
	for {
		select {
		case <-p.ctx.Done():
			ui.cancelTimers("")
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
			for _, slot := range slots {
				if slot.kind != req.key.slot {
					continue
				}
				rows, err := renderSlot(l, call, slot, req)
				if err != nil {
					frame.err = fmt.Errorf("plugin %s: %w", slot.plugin, err)
				} else if len(rows) != 0 {
					if slot.kind == "statusline" {
						if frame.rows == nil {
							frame.rows = make(pluginRows, 2)
						}
						for i, row := range rows {
							frame.rows[i] = append(frame.rows[i], row...)
						}
						continue
					}
					if len(frame.rows) != 0 && slot.kind == "above_prompt" {
						frame.rows = append(frame.rows, nil)
					}
					if slot.onClose != nil {
						frame.closable = append(frame.closable, slot.plugin)
					}
					if (slot.fold || slot.onOpen != nil) && slot.kind == "above_prompt" {
						if frame.folds == nil {
							frame.folds = map[int]string{}
						}
						for i := range rows {
							frame.folds[len(frame.rows)+i] = slot.plugin
						}
					}
					frame.rows = append(frame.rows, rows...)
				}
			}
			post(frame)
		}
	}
}

func pluginContext(l *lua.LState, plugin string, req pluginFrameRequest) lua.LValue {
	ctx := luaapi.ViaJSON(l, map[string]any{
		"project": req.key.project, "session": req.key.session, "width": req.key.width, "focused": req.key.focused, "view": req.view,
		"expanded": req.expanded[plugin], "turn": req.view.Turn,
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

func renderSlot(l *lua.LState, call func(time.Duration, func() error) error, slot pluginSlot, req pluginFrameRequest) (rows pluginRows, err error) {
	ctx := pluginContext(l, slot.plugin, req)
	err = call(20*time.Millisecond, func() error {
		if err := l.CallByParam(lua.P{Fn: slot.render, NRet: 1, Protect: true}, ctx); err != nil {
			return err
		}
		value := l.Get(-1)
		l.Pop(1)
		t, ok := value.(*lua.LTable)
		if !ok {
			return nil
		}
		if slot.kind == "above_prompt" || strings.HasPrefix(slot.kind, "view:") {
			for i := 1; i <= min(20, t.Len()); i++ {
				rows = append(rows, readPluginRow(t.RawGetInt(i)))
			}
		} else if slot.kind == "statusline" {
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
	if key := frame.request.key; key.slot != "" {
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
	var rows []Line
	for _, row := range a.pluginLines("view:"+b.pluginView, a.sessions[b.Session], width, focused) {
		if len(row.Spans) == 0 {
			rows = append(rows, Line{})
		} else {
			rows = append(rows, wrap(row.Spans, width, nil, nil)...)
		}
	}
	if !reflect.DeepEqual(rows, b.lines) {
		b.SetLines(rows)
	}
}

const pluginFoldPrefix = "\x00plugin.fold:"

func (a *App) togglePluginFold(w *Window) bool {
	plugin, ok := strings.CutPrefix(a.line(w).Item, pluginFoldPrefix)
	if !ok || a.plugins == nil {
		return false
	}
	p := a.plugins
	v := a.sessions[w.Buf.Session]
	k := pluginFrameKey{slot: "above_prompt", project: v.Workspace, session: v.Name}
	next := make(map[string]bool)
	for key, open := range p.expanded[k] {
		next[key] = open
	}
	next[plugin] = !next[plugin]
	p.expanded[k] = next
	a.pluginJob(pluginJob{kind: "open", name: plugin, view: v})
	a.dirty = true
	return true
}

func (a *App) pluginLines(slot string, v model.SessionView, w int, focused bool) []Line {
	p := a.plugins
	if p == nil || v.Name == "" || w < 1 {
		return nil
	}
	k := pluginFrameKey{slot, v.Workspace, v.Name, w, focused}
	var status pluginStatus
	if slot == "statusline" {
		warn, _ := a.opt("compactwarn").(lua.LNumber)
		status = pluginStatus{state: viewLabel(v), glyph: a.glyph(v.State), wake: wakeLabel(v), warn: int(warn)}
		if !v.Since.IsZero() && v.State != model.StateIdle {
			status.elapsed = elapsed(a.now().Sub(v.Since))
		}
	}
	expanded := p.expanded[pluginFrameKey{slot: slot, project: v.Workspace, session: v.Name}]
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
			return nil
		}
	}
	var rows []Line
	for i, row := range current.rows {
		var spans []Span
		var ranks []int
		for _, span := range row {
			st := a.th.Fg2
			if group := a.highlight(span.highlight); group != nil {
				st = *group
			}
			spans = append(spans, Span{span.text, st})
			if slot == "statusline" {
				ranks = append(ranks, span.rank)
			}
		}
		line := Line{Spans: spans, Ranks: ranks}
		if plugin := current.folds[i]; plugin != "" {
			line.Item = pluginFoldPrefix + plugin
		}
		rows = append(rows, line)
	}
	return rows
}
