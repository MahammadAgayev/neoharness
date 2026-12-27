package script

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

// promptLimit is how long a callback waits for the person's answer.
const promptLimit = 30 * time.Minute

type outcome struct {
	value any
	err   error
}

// uiCall is an action that a TUI called. A prompt answers the TUI's request
// while the callback waits; the answer is a new request, which waits for
// what the callback does next.
type uiCall struct {
	uiConfig
	prompts chan protocol.UIPrompt
	done    chan outcome
	cancel  context.CancelFunc
	mu      sync.Mutex
	effects []protocol.UIEffect
}

type askedPrompt struct {
	call   *uiCall
	answer chan *string
}

func (c *uiCall) do(effect protocol.UIEffect) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.effects = append(c.effects, effect)
}

func (c *uiCall) take() []protocol.UIEffect {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.effects
	c.effects = nil
	return out
}

func (e *Engine) waitUI(request context.Context, c *uiCall) (any, error) {
	select {
	case p := <-c.prompts:
		return protocol.UIReply{Effects: c.take(), Prompt: &p}, nil
	case r := <-c.done:
		c.cancel()
		return protocol.UIReply{Effects: c.take(), Result: r.value}, r.err
	case <-request.Done():
		c.cancel()
		return nil, request.Err()
	case <-e.done:
		return nil, errStopped
	}
}

// answer gives a prompt the person's text, or nothing when they left it.
func (e *Engine) answer(c Ctx, token string, args map[string]any) (any, error) {
	e.mu.Lock()
	p, ok := e.asked[token]
	delete(e.asked, token)
	e.mu.Unlock()
	if !ok {
		return nil, errors.New("this prompt has ended")
	}
	var value *string
	if s, ok := args["value"].(string); ok {
		value = &s
	}
	p.answer <- value
	return e.waitUI(c.request(), p.call)
}

// ask shows the person a prompt and waits for the answer, which is nil when
// they leave it. It runs in a callback that a TUI called.
func (e *Engine) ask(l *lua.LState, p protocol.UIPrompt) (*string, error) {
	w, call := e.waiting, e.active.ui
	if w == nil || w.thread != l || call == nil {
		return nil, errors.New("ui.pick, ui.input and ui.select need a key or a command in a TUI")
	}
	answer := make(chan *string, 1)
	e.mu.Lock()
	e.askedCount++
	p.Token = fmt.Sprint(e.askedCount)
	e.asked[p.Token] = askedPrompt{call, answer}
	e.mu.Unlock()

	ctx, cancel := context.WithTimeout(w.parent(), promptLimit)
	defer cancel()
	var value *string
	w.release()
	select {
	case call.prompts <- p:
		select {
		case value = <-answer:
		case <-ctx.Done():
		}
	case <-ctx.Done():
	}
	w.acquire()
	e.mu.Lock()
	delete(e.asked, p.Token)
	e.mu.Unlock()
	return value, nil
}

func (e *Engine) luaAskPerson(input bool) lua.LGFunction {
	return func(l *lua.LState) int {
		opts := l.CheckTable(1)
		p := protocol.UIPrompt{Title: optionString(opts, "title"), Value: optionString(opts, "value"), Input: input}
		if p.Title == "" {
			return luaFailure(l, errors.New("the prompt needs a title"))
		}
		if input {
			if hint := optionString(opts, "placeholder"); hint != "" {
				p.Title += " · " + hint
			}
		} else {
			items, ok := opts.RawGetString("items").(*lua.LTable)
			if !ok {
				return luaFailure(l, errors.New("the picker needs items"))
			}
			for i := 1; i <= items.Len(); i++ {
				switch v := items.RawGetInt(i).(type) {
				case lua.LString:
					p.Items = append(p.Items, protocol.UIChoice{ID: string(v), Title: string(v)})
				case *lua.LTable:
					p.Items = append(p.Items, protocol.UIChoice{ID: optionString(v, "id"), Title: optionString(v, "title"), Detail: optionString(v, "detail")})
				}
			}
		}
		value, err := e.ask(l, p)
		if err != nil {
			return luaFailure(l, err)
		}
		if value == nil {
			return luaFailure(l, errors.New("cancelled"))
		}
		l.Push(lua.LString(*value))
		return 1
	}
}

// luaSelect is ui.select(items, opts, fn), the older way to pick: items are
// strings or { label, detail } tables, and fn gets the chosen one and its
// index. Nothing is called when the person leaves the picker.
func (e *Engine) luaSelect(l *lua.LState) int {
	items, opts, fn := l.CheckTable(1), l.OptTable(2, l.NewTable()), l.CheckFunction(3)
	p := protocol.UIPrompt{Title: cmp.Or(optionString(opts, "prompt"), "select")}
	for i := 1; i <= items.Len(); i++ {
		v := items.RawGetInt(i)
		c := protocol.UIChoice{ID: fmt.Sprint(i), Title: v.String()}
		if t, ok := v.(*lua.LTable); ok {
			c.Title, c.Detail = optionString(t, "label"), optionString(t, "detail")
		}
		p.Items = append(p.Items, c)
	}
	value, err := e.ask(l, p)
	if err != nil {
		l.RaiseError("%s", err)
	}
	if value == nil {
		return 0
	}
	i, _ := strconv.Atoi(*value)
	l.Push(fn)
	l.Push(items.RawGetInt(i))
	l.Push(lua.LNumber(i))
	l.Call(2, 0)
	return 0
}

// effect asks the TUI that called to do something.
func (e *Engine) effect(l *lua.LState, name string, effect protocol.UIEffect) int {
	if e.active.ui == nil || e.reading {
		return luaFailure(l, fmt.Errorf("%s needs a key or a command in a TUI", name))
	}
	e.active.ui.captureOptions()
	e.active.ui.do(effect)
	l.Push(lua.LTrue)
	return 1
}

// luaNotify is ui.notify: to the TUI that called, or else to every TUI in the
// project.
func (e *Engine) luaNotify(l *lua.LState) int {
	text := l.CheckString(1)
	if e.active.ui != nil {
		return e.effect(l, "ui.notify", protocol.UIEffect{Notice: text})
	}
	if e.rec.Loading {
		e.rec.Note(text)
		return 0
	}
	if e.reading {
		return luaFailure(l, errReading)
	}
	e.h.PluginNotice(e.active.Project, text)
	return 0
}

// luaPlainNotify is notify: the TUI that called says text, in the color of
// its own messages; a config says it when the TUI starts; else it goes in the
// log.
func (e *Engine) luaPlainNotify(l *lua.LState) int {
	text := l.CheckString(1)
	switch {
	case e.active.ui != nil:
		return e.effect(l, "notify", protocol.UIEffect{Action: "ui.notify", Args: map[string]any{"text": text}})
	case e.rec.Loading:
		e.rec.Note(text)
	default:
		e.log.Info(text, "plugin", e.pluginName())
	}
	return 0
}

// luaCmd is cmd: an ex command for the TUI that called, or for every TUI at
// start when a config loads.
func (e *Engine) luaCmd(l *lua.LState) int {
	line := strings.TrimPrefix(strings.TrimSpace(l.CheckString(1)), ":")
	if e.rec.Loading {
		e.rec.Cmd(line)
		return 0
	}
	if e.waiting == nil {
		return 0
	}
	return e.effect(l, "cmd", protocol.UIEffect{Cmd: line})
}

func (e *Engine) luaOpen(l *lua.LState) int {
	opts := l.CheckTable(1)
	path := optionString(opts, "path")
	if path == "" {
		return luaFailure(l, errors.New("ui.open needs a path"))
	}
	args := map[string]any{"path": path}
	if line, ok := opts.RawGetString("line").(lua.LNumber); ok {
		args["line"] = float64(line)
	}
	return e.effect(l, "ui.open", protocol.UIEffect{Action: "ui.open", Args: args})
}

func (e *Engine) luaUIAction(l *lua.LState, name string) int {
	args, err := luaapi.Args(l.Get(2))
	if err != nil {
		return luaFailure(l, err)
	}
	if !slices.ContainsFunc(protocol.UIActions, func(a protocol.Action) bool { return a.Name == name }) {
		return luaFailure(l, fmt.Errorf("no UI action %q", name))
	}
	return e.effect(l, name, protocol.UIEffect{Action: name, Args: args})
}

// back tells the plugins that the person came back to a project.
func (e *Engine) back(project string, args map[string]any) {
	e.later(func() {
		e.drawMu.Lock()
		var sessions []string
		for k := range e.views {
			if k.project == project {
				sessions = append(sessions, k.session)
			}
		}
		e.drawMu.Unlock()
		for _, s := range sessions {
			e.firePlugin(&protocol.PluginEvent{PluginTarget: e.h.PluginContext(protocol.PluginTarget{Project: project, Session: s}), Name: "ui.back", Data: args})
		}
	})
}
