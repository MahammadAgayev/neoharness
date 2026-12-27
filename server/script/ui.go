package script

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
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
	prompts chan model.UIPrompt
	done    chan outcome
	cancel  context.CancelFunc
	mu      sync.Mutex
	effects []model.UIEffect
}

type askedPrompt struct {
	call   *uiCall
	answer chan *string
}

func (c *uiCall) do(effect model.UIEffect) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.effects = append(c.effects, effect)
}

func (c *uiCall) take() []model.UIEffect {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.effects
	c.effects = nil
	return out
}

func (e *Engine) waitUI(request context.Context, c *uiCall) (any, error) {
	select {
	case p := <-c.prompts:
		return model.UIReply{Effects: c.take(), Prompt: &p}, nil
	case r := <-c.done:
		c.cancel()
		return model.UIReply{Effects: c.take(), Result: r.value}, r.err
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

func (e *Engine) luaAskPerson(input bool) lua.LGFunction {
	return func(l *lua.LState) int {
		w, call := e.waiting, e.active.ui
		if w == nil || w.thread != l || call == nil {
			return luaFailure(l, errors.New("ui.pick and ui.input need a key or a command in a TUI"))
		}
		opts := l.CheckTable(1)
		p := model.UIPrompt{Title: optionString(opts, "title"), Value: optionString(opts, "value"), Input: input}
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
					p.Items = append(p.Items, model.UIChoice{ID: string(v), Title: string(v)})
				case *lua.LTable:
					p.Items = append(p.Items, model.UIChoice{ID: optionString(v, "id"), Title: optionString(v, "title"), Detail: optionString(v, "detail")})
				}
			}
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
		if value == nil {
			return luaFailure(l, errors.New("cancelled"))
		}
		l.Push(lua.LString(*value))
		return 1
	}
}

// effect asks the TUI that called to do something.
func (e *Engine) effect(l *lua.LState, name string, effect model.UIEffect) int {
	if e.active.ui == nil || e.reading {
		return luaFailure(l, fmt.Errorf("%s needs a key or a command in a TUI", name))
	}
	e.active.ui.do(effect)
	l.Push(lua.LTrue)
	return 1
}

// luaNotify is ui.notify: to the TUI that called, or else to every TUI in the
// project.
func (e *Engine) luaNotify(l *lua.LState) int {
	text := l.CheckString(1)
	if e.active.ui != nil {
		return e.effect(l, "ui.notify", model.UIEffect{Notice: text})
	}
	if e.reading {
		return luaFailure(l, errReading)
	}
	e.notice(e.active.Project, text)
	return 0
}

func (e *Engine) notice(project, text string) {
	if h, ok := e.h.(interface{ PluginNotice(project, text string) }); ok {
		h.PluginNotice(project, text)
	}
}

func (e *Engine) luaCmd(l *lua.LState) int {
	line := strings.TrimPrefix(strings.TrimSpace(l.CheckString(1)), ":")
	// The TUI runs what init.lua gives it at startup.
	if e.waiting == nil {
		return 0
	}
	return e.effect(l, "cmd", model.UIEffect{Cmd: line})
}

func (e *Engine) luaUIAction(l *lua.LState, name string) int {
	args, err := luaapi.Args(l.Get(2))
	if err != nil {
		return luaFailure(l, err)
	}
	if !slices.ContainsFunc(model.UIActions, func(a model.Action) bool { return a.Name == name }) {
		return luaFailure(l, fmt.Errorf("no UI action %q", name))
	}
	return e.effect(l, name, model.UIEffect{Action: name, Args: args})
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
			e.firePlugin(&model.PluginEvent{PluginTarget: e.contextFor(model.PluginTarget{Project: project, Session: s}), Name: "ui.back", Data: args})
		}
	})
}
