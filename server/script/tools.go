package script

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type pluginTool struct {
	model.PluginTool
	args   map[string]string
	plugin string
	run    *lua.LFunction
}

func (e *Engine) luaTool(l *lua.LState) int {
	if e.plugins == nil || e.plugins.Name() == "" {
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
	props := map[string]map[string]string{}
	args := map[string]string{}
	required := []string{}
	if t, ok := spec.RawGetString("args").(*lua.LTable); ok {
		t.ForEach(func(k, v lua.LValue) {
			key, kind := lua.LVAsString(k), lua.LVAsString(v)
			help := ""
			if x, ok := v.(*lua.LTable); ok {
				kind, help = optionString(x, "type"), optionString(x, "description")
			}
			base := strings.TrimSuffix(kind, "?")
			if base != "string" && base != "boolean" && base != "number" {
				l.ArgError(1, "invalid argument type for "+key)
				return
			}
			args[key] = kind
			props[key] = map[string]string{"type": base, "description": help}
			if base == kind {
				required = append(required, key)
			}
		})
	}
	roles := []model.Role{model.RoleSession}
	if t, ok := spec.RawGetString("roles").(*lua.LTable); ok {
		roles = nil
		for i := 1; i <= t.Len(); i++ {
			role := model.Role(lua.LVAsString(t.RawGetInt(i)))
			if role != model.RoleSession && role != model.RoleCoordinator {
				l.ArgError(1, "tool roles must be session or coordinator")
				return 0
			}
			roles = append(roles, role)
		}
	}
	schema, _ := json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	})
	e.tools[name] = pluginTool{model.PluginTool{Name: name, Description: description, Roles: roles, Schema: schema},
		args, e.plugins.Name(), fn}
	return 0
}

func (e *Engine) Tools(role model.Role) []model.PluginTool {
	var tools []model.PluginTool
	for _, t := range e.tools {
		if slices.Contains(t.Roles, role) {
			tools = append(tools, t.PluginTool)
		}
	}
	slices.SortFunc(tools, func(a, b model.PluginTool) int { return strings.Compare(a.Name, b.Name) })
	return tools
}

func (e *Engine) CallTool(ctx context.Context, target model.PluginTarget, role model.Role, name string, args map[string]any) (any, error) {
	tool, ok := e.tools[name]
	if !ok || !slices.Contains(tool.Roles, role) {
		return nil, errors.New("plugin tool is not available")
	}
	if err := model.CheckArgs(name, tool.args, args); err != nil {
		return nil, err
	}
	type completion struct {
		value any
		err   error
	}
	result := make(chan completion, 1)
	parent, cancel := context.WithCancel(e.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	err := e.onLua(func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		call := pluginCall{PluginTarget: e.contextFor(target), name: tool.plugin, origin: "tool", parent: parent}
		e.runPlugin(call, tool.run, []lua.LValue{call.luaContext(e.L), luaapi.ViaJSON(e.L, args)}, func(v lua.LValue, err error) {
			var value any
			if err == nil {
				value, err = luaapi.Result(v)
			}
			result <- completion{value, err}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	select {
	case r := <-result:
		return r.value, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.done:
		return nil, errors.New("the script engine stopped")
	}
}
