package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/actionargs"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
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
	args, schema, err := objectSchema(spec.RawGetString("args"), toolTypes)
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

// toolTypes are the argument types of a tool. actionargs.Check only checks
// that an argument is there, so a tool takes no type it cannot check; a
// question also takes integer, which its answer is checked for.
var (
	toolTypes     = []string{"string", "boolean", "number"}
	questionTypes = append(slices.Clone(toolTypes), "integer")
)

// objectSchema is a JSON schema for a table of name = "type", or
// { type, description }; a type that ends in ? may be left out.
func objectSchema(v lua.LValue, types []string) (kinds map[string]string, schema []byte, err error) {
	kinds, props, required := map[string]string{}, map[string]map[string]string{}, []string{}
	if t, ok := v.(*lua.LTable); ok {
		t.ForEach(func(k, v lua.LValue) {
			key, kind, help := lua.LVAsString(k), lua.LVAsString(v), ""
			if x, ok := v.(*lua.LTable); ok {
				kind, help = optionString(x, "type"), optionString(x, "description")
			}
			base := strings.TrimSuffix(kind, "?")
			if !slices.Contains(types, base) && err == nil {
				err = fmt.Errorf("unsupported type %q for %s", kind, key)
			}
			kinds[key], props[key] = kind, map[string]string{"type": base}
			if help != "" {
				props[key]["description"] = help
			}
			if base == kind {
				required = append(required, key)
			}
		})
	}
	schema, _ = json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	})
	return kinds, schema, err
}
