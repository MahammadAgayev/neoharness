package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type pluginJob struct {
	kind, name string
	view       model.SessionView
	args       map[string]any
	timer      *uiTimer
	widget     widgetActionID
	expanded   bool
	turn       context.Context
}

type pluginBinding struct {
	key, ft, mode, name, target string
	remove, remap               bool
	args                        map[string]any
}

type pluginCallback struct {
	plugin string
	fn     *lua.LFunction
}

type pluginUI struct {
	widgets     *[]luaWidget
	commands    map[string]string
	plugins     *luaapi.Plugins
	post        func(evPluginFrame)
	binds       []pluginBinding
	actions     map[string]pluginCallback
	events      map[string][]pluginCallback
	active      string
	job         pluginJob
	nextView    int
	panels      map[string]int
	ctx         context.Context
	client      doer
	resume      chan *uiWait
	waiting     *uiWait
	running     int
	jobs        chan pluginJob
	timers      map[*uiTimer]bool
	actionSpecs map[string]model.Action
}

const localAction = "\x00"

func (ui *pluginUI) api() map[string]lua.LGFunction {
	ui.actions, ui.events = map[string]pluginCallback{}, map[string][]pluginCallback{}
	ui.actionSpecs, ui.timers = map[string]model.Action{}, map[*uiTimer]bool{}
	ui.panels = map[string]int{}
	run := map[string]lua.LGFunction{
		"action": ui.action,
		"bind":   ui.binding(false),
		"unbind": ui.binding(true),
		"on": func(l *lua.LState) int {
			name, fn := l.CheckString(1), l.CheckFunction(2)
			if plugin := ui.plugins.Name(); plugin != "" {
				ui.events[name] = append(ui.events[name], pluginCallback{plugin, fn})
			}
			return 0
		},
		"ui.redraw": func(l *lua.LState) int {
			if ui.waiting == nil || ui.waiting.thread != l {
				return luaapi.Failure(l, errUICallback)
			}
			ui.post(evPluginFrame{redraw: true})
			return 0
		},
		"ui.notify": func(l *lua.LState) int {
			ui.post(evPluginFrame{notice: l.CheckString(1)})
			return 0
		},
		"log": func(l *lua.LState) int {
			ui.post(evPluginFrame{notice: l.CheckString(l.GetTop())})
			return 0
		},
		"cmd": func(l *lua.LState) int {
			ui.post(evPluginFrame{cmd: l.CheckString(1)})
			return 0
		},
		"call":   func(l *lua.LState) int { return ui.call(l, l.CheckString(1), 2) },
		"invoke": ui.invoke,
		"exec": func(l *lua.LState) int {
			w := ui.waiting
			if w == nil || w.thread != l {
				return luaapi.Failure(l, errUICallback)
			}
			return luaapi.Exec(l, w.context(), w.wait)
		},
		"ui.pick":   ui.prompt(false),
		"ui.input":  ui.prompt(true),
		"state.get": ui.state,
		"after":     ui.timer(false),
		"every":     ui.timer(true),
		"ui.open": func(l *lua.LState) int {
			spec := l.CheckTable(1)
			fn, ok := spec.RawGetString("render").(*lua.LFunction)
			title := lua.LVAsString(spec.RawGetString("title"))
			if !ok || title == "" || ui.active == "" {
				l.RaiseError("ui.open needs a title and renderer in a UI callback")
			}
			key := ui.active + "\x00" + ui.job.view.Workspace + "\x00" + ui.job.view.Name + "\x00" + title
			i, exists := ui.panels[key]
			if !exists {
				if len(ui.panels) >= 1024 {
					return luaapi.Failure(l, fmt.Errorf("too many plugin views"))
				}
				ui.nextView++
				i = len(*ui.widgets)
				*ui.widgets = append(*ui.widgets, luaWidget{id: i + 1, place: fmt.Sprintf("view:panel-%d", ui.nextView), plugin: ui.active})
				ui.panels[key] = i
			}
			part := &(*ui.widgets)[i]
			part.render = fn
			name := strings.TrimPrefix(part.place, "view:")
			ui.post(evPluginFrame{title: title, action: pluginJob{name: name, view: ui.job.view}})
			l.Push(lua.LTrue)
			return 1
		},
	}
	for _, name := range []string{"session.list", "session.view", "session.events", "session.open", "session.send", "session.stop", "session.resolve", "session.reopen"} {
		run[name] = func(l *lua.LState) int { return ui.call(l, name, 1) }
	}
	return run
}

func (ui *pluginUI) action(l *lua.LState) int {
	spec := l.CheckTable(1)
	plugin := ui.plugins.Name()
	if plugin == "" {
		return 0
	}
	command := lua.LVAsString(spec.RawGetString("command"))
	name := lua.LVAsString(spec.RawGetString("name"))
	if name == "" {
		l.RaiseError("action needs a name")
	}
	if lua.LVAsString(spec.RawGetString("where")) == "tui" {
		fn, ok := spec.RawGetString("run").(*lua.LFunction)
		if !ok {
			l.RaiseError("UI action needs a run function")
		}
		name = localAction + name
		ui.actions[name] = pluginCallback{plugin, fn}
		specs := model.Action{Name: strings.TrimPrefix(name, localAction), Where: "tui", Plugin: plugin,
			Title: lua.LVAsString(spec.RawGetString("title")), Args: map[string]string{}}
		if args, ok := spec.RawGetString("args").(*lua.LTable); ok {
			args.ForEach(func(k, v lua.LValue) { specs.Args[k.String()] = v.String() })
		}
		ui.actionSpecs[specs.Name] = specs
	}
	if command != "" && strings.Trim(command, "abcdefghijklmnopqrstuvwxyz0123456789_-") == "" {
		ui.commands[command] = name
	}
	return 0
}

func (ui *pluginUI) binding(remove bool) lua.LGFunction {
	return func(l *lua.LState) int {
		plugin := ui.plugins.Name()
		if plugin == "" {
			return 0
		}
		n := 3
		if remove {
			n = 2
		}
		opts := l.OptTable(n, l.NewTable())
		args, err := luaapi.Args(opts.RawGetString("args"))
		if err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		bind := pluginBinding{key: l.CheckString(1), ft: lua.LVAsString(opts.RawGetString("ft")),
			remove: remove, remap: lua.LVAsBool(opts.RawGetString("remap")), args: args}
		if !remove {
			switch rhs := l.Get(2).(type) {
			case lua.LString:
				bind.target = string(rhs)
			case *lua.LFunction:
				bind.name = fmt.Sprintf("%s%s.bind.%d", localAction, plugin, len(ui.binds))
				ui.actions[bind.name] = pluginCallback{plugin, rhs}
			default:
				l.ArgError(2, "expected an action, key sequence, or function")
			}
		}
		add := func(mode string) {
			copy := bind
			copy.mode = mode
			ui.binds = append(ui.binds, copy)
		}
		if modes, ok := opts.RawGetString("mode").(*lua.LTable); ok {
			modes.ForEach(func(_, mode lua.LValue) { add(lua.LVAsString(mode)) })
		} else {
			add(lua.LVAsString(opts.RawGetString("mode")))
		}
		return 0
	}
}

func (ui *pluginUI) run(l *lua.LState, job pluginJob) {
	run := func(cb pluginCallback) {
		if cb.fn == nil {
			return
		}
		ui.runCallback(l, job, cb)
	}
	switch job.kind {
	case "timer":
		if job.timer.ctx.Err() != nil {
			ui.stopTimer(job.timer)
		} else if ui.timers[job.timer] {
			run(job.timer.cb)
		}
	case "timer-ended":
		ui.stopTimer(job.timer)
	case "event":
		for _, cb := range ui.events[job.name] {
			run(cb)
		}
	case "widget":
		for _, part := range *ui.widgets {
			if part.id != job.widget.owner.index {
				continue
			}
			fn := part.onOpen
			if job.widget.action == widgetClose {
				fn = part.onClose
			}
			run(pluginCallback{part.plugin, fn})
			break
		}
	default:
		if spec, ok := ui.actionSpecs[strings.TrimPrefix(job.name, localAction)]; ok {
			if err := model.CheckArgs(spec.Name, spec.Args, job.args); err != nil {
				ui.post(evPluginFrame{err: err})
				return
			}
		}
		run(ui.actions[job.name])
	}
}

func (a *App) pluginJob(job pluginJob) {
	if a.plugins != nil {
		turn := a.plugins.turns[job.view.Name]
		if turn.id != "" && turn.id == job.view.Turn {
			job.turn = turn.ctx
		}
		select {
		case a.plugins.jobs <- job:
		default:
			a.notify("plugin UI is busy", a.th.Fg3)
		}
	}
}

func (a *App) pluginEvent(name string, v model.SessionView, args map[string]any) {
	a.pluginJob(pluginJob{kind: "event", name: name, view: v, args: args})
}

func (a *App) runPluginCommand(action, session, origin string, args map[string]any) {
	if name, local := strings.CutPrefix(action, localAction); local {
		v := a.sessions[session]
		v.Workspace = a.workspace
		a.pluginJob(pluginJob{kind: origin, name: localAction + name, view: v, args: args})
		return
	}
	if fn, ok := a.uiAction(action, args); ok {
		fn()
		return
	}
	a.doPluginAction(action, session, args)
}

func (a *App) receivePluginUI(frame evPluginFrame) {
	p := a.plugins
	if frame.redraw {
		p.revision++
		a.dirty = true
	}
	if frame.notice != "" {
		a.notify(frame.notice, a.th.Fg3)
	}
	if frame.prompt != nil {
		a.openPluginPrompt(frame.prompt)
	}
	if frame.promptClosed != nil && a.picker != nil && a.picker.plugin == frame.promptClosed {
		a.closePicker()
	}
	if frame.cmd != "" {
		a.exec(frame.cmd)
	}
	if req := frame.requestUI; req != nil {
		fn, ok := a.uiAction(req.name, req.args)
		if ok {
			fn()
		}
		req.done <- ok
	}
	if frame.title != "" && frame.action.view.Workspace == a.workspace {
		p.revision++
		a.showPluginView(frame.action.name, frame.title, frame.action.view.Name)
	}
	if frame.actions != nil {
		p.actions = frame.actions
	}
	if frame.binds == nil {
		return
	}
	for _, bind := range frame.binds {
		op := mapOp{lhs: bind.key, ft: bind.ft, del: bind.remove, remap: bind.remap}
		action := bind.name
		if _, local := p.actions[bind.target]; action == "" && local {
			action = localAction + bind.target
		}
		if action == "" {
			for _, registered := range p.commands {
				if strings.TrimPrefix(registered, localAction) == bind.target {
					action = registered
					break
				}
			}
		}
		if action == "" && strings.Contains(bind.target, ".") && !strings.ContainsAny(bind.target, "<: ") {
			action = bind.target
		}
		if action == "" {
			op.rhs = bind.target
		} else {
			op.fn = func(int) { a.runPluginCommand(action, a.cur.Buf.Session, "key", bind.args) }
		}
		op.insert = bind.mode == "i"
		p.binds = append(p.binds, op)
	}
	a.buildMaps()
}

func (a *App) closePluginRows(w *Window) bool {
	if a.plugins == nil || w.Buf.Kind != KindChat {
		return false
	}
	closed := false
	seen := make(map[widgetActionID]bool)
	for _, row := range w.dock.rows {
		if row.widget == nil || seen[row.widget.close] {
			continue
		}
		id := row.widget.close
		seen[id] = true
		closed = a.dispatchWidgetAction(id) || closed
	}
	return closed
}
