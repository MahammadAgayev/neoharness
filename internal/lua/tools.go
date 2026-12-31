package lua

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	lua "github.com/yuin/gopher-lua"
)

type pluginTool struct {
	protocol.PluginTool
	args   map[string]string
	plugin string
	run    *lua.LFunction
}

func (e *Engine) luaTool(l *lua.LState) int {
	if e.plugins.name == "" {
		l.RaiseError("tool must run while loading a server plugin")
		return 0
	}
	spec := l.CheckTable(1)
	name, description := optionString(spec, "name"), optionString(spec, "description")
	fn, ok := spec.RawGetString("run").(*lua.LFunction)
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_-") != "" || description == "" || !ok {
		l.ArgError(1, "tool needs a name, description and run function")
		return 0
	}
	if _, exists := e.tools[name]; exists {
		l.ArgError(1, "tool is already registered: "+name)
		return 0
	}
	args, schema, err := scripting.Schema(schemaFields(spec.RawGetString("args")), scripting.ToolTypes)
	if err != nil {
		l.ArgError(1, err.Error())
		return 0
	}
	e.tools[name] = pluginTool{protocol.PluginTool{Name: name, Description: description, Schema: schema},
		args, e.plugins.name, fn}
	return 0
}

func (e *Engine) Tools() []protocol.PluginTool {
	var tools []protocol.PluginTool
	for _, t := range e.tools {
		tools = append(tools, t.PluginTool)
	}
	slices.SortFunc(tools, func(a, b protocol.PluginTool) int { return strings.Compare(a.Name, b.Name) })
	return tools
}

func (e *Engine) CallTool(ctx context.Context, target protocol.PluginTarget, name string, args map[string]any) (any, error) {
	tool, ok := e.tools[name]
	if !ok {
		return nil, errors.New("plugin tool is not available")
	}
	if err := actionargs.Check(name, tool.args, args); err != nil {
		return nil, err
	}
	return e.runAndWait(ctx, tool.plugin, "tool", target, tool.run, args, nil)
}

// schemaFields reads a table of name = "type", or { type, description }.
func schemaFields(v lua.LValue) map[string]scripting.Field {
	fields := map[string]scripting.Field{}
	t, ok := v.(*lua.LTable)
	if !ok {
		return fields
	}
	t.ForEach(func(k, v lua.LValue) {
		f := scripting.Field{Type: lua.LVAsString(v)}
		if x, ok := v.(*lua.LTable); ok {
			f = scripting.Field{Type: optionString(x, "type"), Help: optionString(x, "description")}
		}
		fields[lua.LVAsString(k)] = f
	})
	return fields
}
