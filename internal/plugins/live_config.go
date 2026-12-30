package plugins

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

// uiConfig holds the option values of a suspended UI call. While it owns
// Lua it uses the same o table as init.lua, so aliases to the table work.
// When it yields, the next callback gets the server's values back.
type uiConfig struct {
	startOptions  map[string]any
	values, saved map[string]lua.LValue
	table         *lua.LTable
}

func (c *uiCall) loadOptions(l *lua.LState) {
	c.table, _ = l.GetField(l.GetGlobal("neoharness"), "o").(*lua.LTable)
	if c.table == nil {
		return
	}
	c.saved = make(map[string]lua.LValue, len(protocol.UIOptionNames))
	first := c.values == nil
	if first {
		c.values = make(map[string]lua.LValue, len(protocol.UIOptionNames))
	}
	for _, name := range protocol.UIOptionNames {
		before := c.table.RawGetString(name)
		c.saved[name] = before
		if first {
			c.values[name] = before
			if value, ok := c.startOptions[name]; ok {
				c.values[name] = luaapi.ToLua(l, value)
			}
		}
		c.table.RawSetString(name, c.values[name])
	}
}

func (c *uiCall) captureOptions() {
	if c.table == nil {
		return
	}
	args := map[string]any{}
	for _, name := range protocol.UIOptionNames {
		value := c.table.RawGetString(name)
		if value == c.values[name] {
			continue
		}
		switch value.(type) {
		case lua.LBool, lua.LNumber, lua.LString:
			args[name] = luaapi.ToGo(value)
		default:
			args[name] = nil
		}
		c.values[name] = value
	}
	if len(args) > 0 {
		c.do(protocol.UIEffect{Action: "config.options", Args: args})
	}
}

func (c *uiCall) unloadOptions() {
	if c.table == nil {
		return
	}
	c.captureOptions()
	for name, value := range c.saved {
		c.table.RawSetString(name, value)
	}
}

func (e *Engine) liveHighlight(start lua.LGFunction) lua.LGFunction {
	return func(l *lua.LState) int {
		if e.rec.Loading {
			return start(l)
		}
		if e.active.ui == nil {
			return 0
		}
		group := l.CheckString(1)
		opts, err := luaapi.Args(l.CheckTable(2))
		if err != nil {
			return luaFailure(l, fmt.Errorf("hl: %w", err))
		}
		return e.effect(l, "hl", protocol.UIEffect{Action: "config.highlight", Args: map[string]any{"group": group, "style": opts}})
	}
}
