package app

import (
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/render"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// pluginSet is what the server's init.lua and plugins add to this TUI. They
// run in the server: it sends binds, colors and options as data, and rows to
// draw; a key or a command calls an action there.
type pluginSet struct {
	protocol.PluginUI
	// defaults are the binds of defaults.lua, and maps those of the plugins
	// and then init.lua, over them.
	defaults, maps []mapOp
	highlights     map[string]tcell.Style
	liveOptions    map[string]any
}

// bindWait is how long a key waits for the server to answer a bind that runs
// there, so the next key sees what it did.
const bindWait = 200 * time.Millisecond

// loadPlugins reads what the server's config adds. A TUI that has the same
// already keeps it, unless force says the server loaded it again.
func (a *App) loadPlugins(force bool) {
	ui, err := a.srv.Plugins()
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	if force || !a.pluginsLoaded || !reflect.DeepEqual(ui, a.plugins.PluginUI) {
		a.setPlugins(ui)
	}
	if a.starting {
		a.startCmds = ui.Cmds
	} else if force {
		a.runStartCommands(ui.Cmds)
	}
}

func (a *App) setPlugins(ui protocol.PluginUI) {
	if a.picker != nil && a.picker.plugin != nil {
		a.closePicker()
	}
	switch {
	case ui.Error != "" && ui.Error != a.plugins.Error:
		a.notify(ui.Error, a.th.Alert)
	case ui.Error == "" && a.plugins.Error != "":
		a.notify("the config loads again", a.th.Done)
	}
	a.pluginsLoaded = true
	a.plugins = pluginSet{PluginUI: ui, highlights: map[string]tcell.Style{}, liveOptions: map[string]any{}}
	if a.th.Markdown != nil {
		a.th.Markdown.Close()
	}
	a.th = styled.NewTheme(a.s.Colors())
	a.ed.th = a.th
	a.highlights = nil
	if src := ui.Renderers["markdown"]; src != "" {
		md, err := render.New(src, styled.Width)
		if err != nil {
			a.notify("markdown renderer: "+err.Error(), a.th.Alert)
		}
		a.th.Markdown = md
	}
	for name, group := range ui.Highlights {
		if a.th.NoColor {
			break
		}
		style, err := highlightStyle(name, group, a.th.TrueColor)
		if err != nil {
			a.notify(err.Error(), a.th.Wait)
			continue
		}
		a.plugins.highlights[name] = style
	}
	for _, name := range slices.Sorted(maps.Keys(ui.Colors)) {
		if err := a.setHighlight(name, ui.Colors[name]); err != nil {
			a.notify(err.Error(), a.th.Wait)
		}
	}
	for _, note := range ui.Notes {
		a.notify(note, a.th.Wait)
	}
	var fromInit []mapOp
	for _, b := range ui.Binds {
		op := mapOp{lhs: b.Key, rhs: b.Keys, ft: b.FT, del: b.Remove, remap: b.Remap, insert: b.Insert}
		if b.From == protocol.BindInit {
			op.leader = leaderKey(b.Leader)
		}
		if b.Action != "" {
			op.fn = func(int) { a.runPluginAction(b.Action, a.ed.cur.Buf.Session, b.Args, false, bindWait) }
		}
		switch b.From {
		case protocol.BindDefaults:
			a.plugins.defaults = append(a.plugins.defaults, op)
		case protocol.BindInit:
			fromInit = append(fromInit, op)
		default:
			a.plugins.maps = append(a.plugins.maps, op)
		}
	}
	// A plugin's binds go under init.lua's.
	a.plugins.maps = append(a.plugins.maps, fromInit...)
	a.refreshConfig()
}

func (a *App) refreshConfig() {
	mark, _ := a.opt("prompt_marker").(string)
	if strings.ContainsFunc(mark, unicode.IsControl) || styled.Width(mark) > 12 {
		a.notify("prompt.marker needs printable text at most 12 cells wide", a.th.Alert)
		mark = ""
	}
	a.th.PromptMarker = mark
	a.ed.buildMaps(a.leader(), a.plugins.defaults, a.plugins.maps)
	turns := a.useTurnLayout()
	for _, b := range a.bufs {
		if e := b.Edit(); e != nil {
			e.Redraw()
		}
		if c := b.Chat(); c != nil {
			c.Redraw(turns)
		}
	}
	a.dirty = true
}

func (a *App) runStartCommands(cmds []string) {
	for _, c := range cmds {
		a.exec(c)
	}
}

type evPluginReply struct {
	call      serverapi.Call
	reply     protocol.UIReply
	err       error
	immediate bool
}

func (evPluginReply) When() time.Time { return time.Now() }

// runPluginAction runs an action off the key loop. say shows that it runs.
// A key waits up to wait for the reply, so the next key sees what it did.
func (a *App) runPluginAction(name, session string, args map[string]any, say bool, wait time.Duration) {
	if fn, ok := a.uiAction(name, args); ok {
		fn()
		return
	}
	if say {
		a.notify(runningNotice(name), a.th.Fg3)
	}
	a.callPlugin(serverapi.Call{Name: name, Args: args, Project: a.srv.workspace, Session: session}, wait)
}

func runningNotice(name string) string { return "running " + name + "…" }

// callPlugin calls an action in the server. The reply comes as an event;
// with a wait, it is taken at once when it is there in time.
func (a *App) callPlugin(call serverapi.Call, wait time.Duration) {
	d, ok := a.srv.Client.(doer)
	if !ok {
		a.notify("this server runs no actions", a.th.Alert)
		return
	}
	call.UI = true
	call.UIOptions = make(map[string]any, len(protocol.UIOptionNames))
	for _, name := range protocol.UIOptionNames {
		call.UIOptions[name] = a.opt(name)
	}
	// 0: the key waits, 1: the reply came in time, 2: the key went on.
	var state atomic.Int32
	replied := make(chan evPluginReply, 1)
	go func() {
		ev := evPluginReply{call: call}
		var raw json.RawMessage
		if raw, ev.err = d.Do(call); ev.err == nil {
			ev.err = json.Unmarshal(raw, &ev.reply)
		}
		if wait > 0 && state.CompareAndSwap(0, 1) {
			replied <- ev
			return
		}
		a.s.Post(ev)
	}()
	if wait == 0 {
		return
	}
	select {
	case ev := <-replied:
		ev.immediate = true
		a.receivePluginReply(ev)
	case <-time.After(wait):
		if !state.CompareAndSwap(0, 2) {
			ev := <-replied
			ev.immediate = true
			a.receivePluginReply(ev)
		}
	}
}

func (a *App) receivePluginReply(ev evPluginReply) {
	if a.notice == runningNotice(ev.call.Name) {
		a.notice, a.dirty = "", true
	}
	here := ev.call.Project == a.srv.workspace
	if p := ev.reply.Prompt; p != nil {
		defer a.openPluginPrompt(ev.call, *p, here, ev.immediate)
	}
	if !here {
		return
	}
	if ev.err != nil {
		a.notify(ev.err.Error(), a.th.Alert)
		return
	}
	for _, e := range ev.reply.Effects {
		a.runEffect(e)
	}
	if text, ok := ev.reply.Result.(string); ok && text != "" {
		a.notify(text, a.th.Fg3)
	} else if !ok && ev.reply.Result != nil {
		b, _ := json.Marshal(ev.reply.Result)
		a.notify(string(b), a.th.Fg3)
	}
}

// runEffect does what a plugin asked of this TUI.
func (a *App) runEffect(e protocol.UIEffect) {
	switch {
	case e.Notice != "":
		a.notify(e.Notice, a.th.Fg3)
	case e.Cmd != "":
		a.exec(e.Cmd)
	case e.Buffer != nil:
		a.openUIBuffer(e.Buffer)
	case e.Action == "ui.open":
		path, _ := e.Args["path"].(string)
		line, _ := e.Args["line"].(float64)
		a.openFile(path, int(line))
	case e.Action == "config.highlight":
		group, _ := e.Args["group"].(string)
		style, _ := e.Args["style"].(map[string]any)
		if err := a.setHighlight(group, style); err != nil {
			a.notify(err.Error(), a.th.Wait)
		} else {
			a.refreshConfig()
		}
	case e.Action == "config.options":
		for _, name := range protocol.UIOptionNames {
			if value, ok := e.Args[name]; ok {
				a.plugins.liveOptions[name] = value
			}
		}
		a.refreshConfig()
	default:
		if fn, ok := a.uiAction(e.Action, e.Args); ok {
			fn()
		}
	}
}

// pluginPrompt makes a picker one that a plugin waits on.
type pluginPrompt struct {
	input  bool
	answer func(*string)
}

func (a *App) openPluginPrompt(call serverapi.Call, p protocol.UIPrompt, here, immediate bool) {
	answer := func(value *string) {
		next := call
		next.Kind, next.Name, next.Args = "answer", p.Token, map[string]any{}
		if value != nil {
			next.Args["value"] = *value
		}
		a.callPlugin(next, 0)
	}
	// A plugin should never replace the person's active prompt or picker.
	if !here || a.ed.mode != modeNormal && !(immediate && (a.ed.mode == modeInsert || a.ed.mode == modeVisual)) {
		answer(nil)
		return
	}
	if a.ed.mode == modeInsert {
		a.ed.insertKey("<Esc>", keyEvent("<Esc>"))
	} else if a.ed.mode == modeVisual {
		a.ed.escape()
	}
	var rows []pickItem
	for _, c := range p.Items {
		rows = append(rows, pickItem{label: c.Title, detail: c.Detail, value: c.ID})
	}
	a.openPicker(p.Title, func(q string) []pickItem { return fuzzy(rows, q) })
	a.picker.plugin = &pluginPrompt{p.Input, answer}
	if p.Input {
		a.picker.text = []rune(p.Value)
		a.picker.cur = len(a.picker.text)
	}
	a.dirty = true
}

func (p *picker) answerPlugin(accept bool) {
	switch {
	case accept && p.plugin.input:
		text := string(p.text)
		p.plugin.answer(&text)
	case accept && p.sel < len(p.items):
		p.plugin.answer(&p.items[p.sel].value)
	default:
		p.plugin.answer(nil)
	}
}

func widgetsAt(place string, v protocol.SessionView) []protocol.Widget {
	var out []protocol.Widget
	for _, w := range v.Widgets {
		if w.Place == place {
			out = append(out, w)
		}
	}
	return out
}

func (a *App) widgetLine(row []protocol.WidgetSpan, v protocol.SessionView, focused bool) styled.Line {
	var line styled.Line
	for _, span := range row {
		text := span.Text
		if span.Field != "" {
			value := a.widgetField(span.Field, v)
			if value == "" {
				continue
			}
			if text == "" {
				text = "%s"
			}
			text = strings.Replace(text, "%s", value, 1)
		}
		group := span.HL
		if !focused && span.HLNC != "" {
			group = span.HLNC
		}
		st := a.th.Fg2
		if style := a.highlight(group); style != nil {
			st = *style
		}
		if span.Bold {
			st = st.Bold(true)
		}
		line.Spans = append(line.Spans, styled.Span{Text: text, Style: st})
		line.Ranks = append(line.Ranks, span.Rank)
	}
	return line
}

// widgetField is a value that changes with no update from the server, or that
// the TUI names its own way.
func (a *App) widgetField(name string, v protocol.SessionView) string {
	switch name {
	case "glyph":
		return a.glyph(v.State)
	case "state":
		return styled.ViewLabel(v)
	case "wake":
		return wakeLabel(v)
	case "elapsed":
		if !v.Since.IsZero() && v.State != protocol.StateIdle {
			return buffers.Elapsed(a.now().Sub(v.Since))
		}
	}
	return ""
}

func (a *App) widgetBlock(rows [][]protocol.WidgetSpan, v protocol.SessionView, focused bool) textBlock {
	block := textBlock{wrap: true}
	for _, row := range rows {
		block.rows = append(block.rows, a.widgetLine(row, v, focused))
	}
	return block
}

// dockRows are the widgets above a chat's prompt. A fold is open or closed
// in this window only.
func (a *App) dockRows(w *Window, focused bool) []styled.Line {
	v := a.srv.sessions[w.Buf.Session]
	stack := widgetStack{gap: 1}
	for _, widget := range widgetsAt("above_prompt", v) {
		rows, sign := widget.Rows, "▾ "
		if widget.Fold && !w.folds[v.Name+"/"+widget.ID] {
			rows, sign = rows[:1], "▸ "
		}
		block := a.widgetBlock(rows, v, focused)
		if widget.Fold {
			block.rows[0].Spans = append([]styled.Span{{Text: sign, Style: a.th.Fg3}}, block.rows[0].Spans...)
		}
		for i := range block.rows {
			block.rows[i].Widget = &widget
		}
		stack.children = append(stack.children, block)
	}
	return stack.lines(a.ed.textWidth(w))
}

func (w *Window) toggleWidget(session string, widget protocol.Widget) {
	if w.folds == nil {
		w.folds = map[string]bool{}
	}
	key := session + "/" + widget.ID
	w.folds[key] = !w.folds[key]
}

// openWidget is za and <CR> on a widget's rows; false when they do nothing
// there.
func (a *App) openWidget(w *Window) bool {
	widget := a.ed.line(w).Widget
	if widget == nil || !widget.Fold && widget.Open == "" {
		return false
	}
	if widget.Fold {
		w.toggleWidget(w.Buf.Session, *widget)
	}
	if widget.Open != "" {
		a.runPluginAction(widget.Open, w.Buf.Session, nil, false, 0)
	}
	return true
}

func (a *App) toggleWidgets(plugin string) {
	for _, widget := range widgetsAt("above_prompt", a.srv.sessions[a.ed.cur.Buf.Session]) {
		if widget.Fold && widget.Plugin == plugin {
			a.ed.cur.toggleWidget(a.ed.cur.Buf.Session, widget)
			return
		}
	}
	a.notify("no "+plugin+" to open", a.th.Fg3)
}

// closeWidgets closes the widgets above a chat's prompt that can close. They
// go at once; the server hears of it after.
func (a *App) closeWidgets(w *Window) bool {
	v, ok := a.srv.sessions[w.Buf.Session]
	if !ok || w.Buf.Kind != buffers.KindChat {
		return false
	}
	closes := func(x protocol.Widget) bool { return x.Place == "above_prompt" && x.Close != "" }
	if !slices.ContainsFunc(v.Widgets, closes) {
		return false
	}
	for _, x := range v.Widgets {
		if closes(x) {
			a.runPluginAction(x.Close, v.Name, nil, false, 0)
		}
	}
	v.Widgets = slices.DeleteFunc(slices.Clone(v.Widgets), closes)
	a.srv.sessions[v.Name] = v
	return true
}

func (a *App) openPluginView(command, session string) {
	if session == "" {
		session = a.srv.lastSession()
	}
	if !a.knownSession(session) {
		return
	}
	name := "neoharness://" + a.srv.workspace + "/plugin/" + command + "/" + session
	b := a.bufs[name]
	if b == nil {
		b = buffers.New(name, buffers.KindPlugin, &buffers.Plugin{View: command})
		b.Workspace, b.Session = a.srv.workspace, session
		b.Title = session + " " + a.plugins.Views[command]
		a.bufs[name] = b
	}
	a.ed.cur.show(b)
	a.ed.cur.Follow = false
}

// openUIBuffer shows a plugin's buffer in the window. The rows are styled as
// they draw, so a change of colors shows.
func (a *App) openUIBuffer(buf *protocol.UIBuffer) {
	name := "neoharness://plugin/buffer/" + buf.Name
	b := a.bufs[name]
	if b == nil {
		b = buffers.New(name, buffers.KindPlugin, nil)
		a.bufs[name] = b
	}
	p := &buffers.Plugin{UI: buf}
	// A key can come before the next draw, and it needs the lines.
	p.SetLines(a.uiBufferLines(buf, a.ed.textWidth(a.ed.cur), true))
	b.Title, b.Content = buf.Title, p
	a.ed.cur.show(b)
	a.ed.cur.Follow = false
}

func (a *App) uiBufferLines(buf *protocol.UIBuffer, width int, focused bool) []styled.Line {
	var stack widgetStack
	for i, row := range buf.Lines {
		line := a.widgetLine(row.Spans, protocol.SessionView{State: row.State}, focused)
		line.Prefix = []styled.Span{{Text: " ", Style: a.th.Fg}}
		line.Item = strconv.Itoa(i)
		// Wrapping drops spaces, which line up the columns of a row that fits.
		block := textBlock{rows: []styled.Line{line}}
		block.wrap = block.measure(widgetSize{math.MaxInt, 1}).w > width
		stack.children = append(stack.children, block)
	}
	return stack.lines(width)
}

// enterUILine runs what a plugin's buffer has for <CR> on a line.
func (a *App) enterUILine(l styled.Line) bool {
	p, ok := a.ed.cur.Buf.Content.(*buffers.Plugin)
	if !ok || p.UI == nil {
		return false
	}
	if i, err := strconv.Atoi(l.Item); err == nil && p.UI.Lines[i].Enter != nil {
		a.runEffect(*p.UI.Lines[i].Enter)
	}
	return true
}

func (a *App) renderPluginView(w *Window, focused bool) {
	p, ok := w.Buf.Content.(*buffers.Plugin)
	if !ok {
		return
	}
	if p.UI != nil {
		p.SetLines(a.uiBufferLines(p.UI, a.ed.textWidth(w), focused))
		return
	}
	v := a.srv.sessions[w.Buf.Session]
	var stack widgetStack
	for _, widget := range widgetsAt("view:"+p.View, v) {
		stack.children = append(stack.children, a.widgetBlock(widget.Rows, v, focused))
	}
	p.SetLines(stack.lines(a.ed.textWidth(w)))
}

func (a *App) pluginStatusLine(area styled.Rect, v protocol.SessionView, focused bool, bar tcell.Style) bool {
	widgets := widgetsAt("statusline", v)
	if len(widgets) == 0 {
		return false
	}
	var left, right []protocol.WidgetSpan
	for _, w := range widgets {
		left = append(left, w.Rows[0]...)
		right = append(right, w.Right...)
	}
	leftLine := a.widgetLine(left, v, focused)
	if len(leftLine.Spans) == 0 {
		leftLine.Spans = []styled.Span{{Text: v.Name, Style: a.th.Fg2}}
	}
	leftBlock := textBlock{rows: []styled.Line{onStatusBar(leftLine, bar)}}
	leftWidth := leftBlock.measure(widgetSize{area.W, 1}).w
	spans, rightWidth := fitStatus(a.widgetLine(right, v, focused), area.W-leftWidth-1)
	rightBlock := textBlock{rows: []styled.Line{onStatusBar(styled.Line{Spans: spans}, bar)}}
	rightArea := styled.Rect{X: area.X + area.W - rightWidth, Y: area.Y, W: rightWidth, H: 1}
	node := renderNode{bounds: area, children: []renderNode{leftBlock.layout(area), rightBlock.layout(rightArea)}}
	node.draw(a.s.In(area))
	return true
}
func onStatusBar(line styled.Line, bar tcell.Style) styled.Line {
	for i := range line.Spans {
		line.Spans[i].Style = styled.Overlay(line.Spans[i].Style, bar)
	}
	return line
}

func fitStatus(row styled.Line, room int) ([]styled.Span, int) {
	type part struct {
		span styled.Span
		rank int
	}
	parts := make([]part, len(row.Spans))
	for i, span := range row.Spans {
		parts[i] = part{span, row.Ranks[i]}
	}
	for len(parts) > 0 {
		spans := make([]styled.Span, 0, len(parts))
		cells, lowest := 0, 0
		for i, p := range parts {
			if i == 0 {
				p.span.Text = strings.TrimPrefix(p.span.Text, " · ")
			}
			cells += styled.Width(p.span.Text)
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
