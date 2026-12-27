package tui

import (
	"context"
	"errors"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	lua "github.com/yuin/gopher-lua"
)

type pluginChoice struct{ id, title, detail string }

type pluginPrompt struct {
	title, value string
	input        bool
	choices      []pluginChoice
	done         chan *string
	ctx          context.Context
}

func (ui *pluginUI) prompt(input bool) lua.LGFunction {
	return func(l *lua.LState) int {
		w := ui.waiting
		if w == nil || w.thread != l {
			return luaapi.Failure(l, errUICallback)
		}
		opts := l.CheckTable(1)
		p := &pluginPrompt{title: lua.LVAsString(opts.RawGetString("title")),
			value: lua.LVAsString(opts.RawGetString("value")), input: input, done: make(chan *string, 1), ctx: w.context()}
		if p.title == "" {
			return luaapi.Failure(l, errors.New("the prompt needs a title"))
		}
		if !input {
			items, ok := opts.RawGetString("items").(*lua.LTable)
			if !ok {
				return luaapi.Failure(l, errors.New("the picker needs items"))
			}
			for i := 1; i <= items.Len(); i++ {
				switch v := items.RawGetInt(i).(type) {
				case lua.LString:
					p.choices = append(p.choices, pluginChoice{id: string(v), title: string(v)})
				case *lua.LTable:
					p.choices = append(p.choices, pluginChoice{id: lua.LVAsString(v.RawGetString("id")),
						title: lua.LVAsString(v.RawGetString("title")), detail: lua.LVAsString(v.RawGetString("detail"))})
				}
			}
		} else if placeholder := lua.LVAsString(opts.RawGetString("placeholder")); placeholder != "" {
			p.title += " · " + placeholder
		}
		var value *string
		w.wait(func() {
			ui.post(evPluginFrame{prompt: p})
			select {
			case value = <-p.done:
			case <-p.ctx.Done():
				ui.post(evPluginFrame{promptClosed: p})
			}
		})
		if value == nil {
			return luaapi.Failure(l, errors.New("cancelled"))
		}
		l.Push(lua.LString(*value))
		return 1
	}
}

func (a *App) openPluginPrompt(p *pluginPrompt) {
	// A plugin should never replace the person's active prompt or picker.
	if a.mode != modeNormal || p.ctx.Err() != nil {
		p.done <- nil
		return
	}
	var rows []pickItem
	for _, c := range p.choices {
		rows = append(rows, pickItem{label: c.title, detail: c.detail, value: c.id})
	}
	a.openPicker(p.title, func(q string) []pickItem { return fuzzy(rows, q) })
	a.picker.plugin = p
	a.dirty = true
	if p.input {
		a.picker.text = []rune(p.value)
		a.picker.cur = len(a.picker.text)
	}
}

func (p *picker) completePluginPrompt(accept bool) {
	var result *string
	if accept && p.plugin.ctx.Err() == nil {
		switch {
		case p.plugin.input:
			text := string(p.text)
			result = &text
		case p.sel < len(p.items):
			result = &p.items[p.sel].value
		}
	}
	p.plugin.done <- result
}
