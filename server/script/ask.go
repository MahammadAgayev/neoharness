package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/model"
	lua "github.com/yuin/gopher-lua"
)

type askHost interface {
	AskConversation(context.Context, model.PluginTarget, string, string, json.RawMessage, time.Duration) (json.RawMessage, error)
}

type question struct {
	target  model.PluginTarget
	text    string
	fields  map[string]string
	schema  []byte
	timeout time.Duration
}

func (e *Engine) luaAsk(l *lua.LState) int {
	if e.waiting == nil || e.waiting.thread != l || e.readingBoard {
		return luaFailure(l, errors.New("session.ask must run in a server plugin action, event or timer"))
	}
	args := l.CheckTable(1)
	q := question{target: e.stateTarget(args), text: optionString(args, "prompt"), fields: map[string]string{}}
	if q.text == "" || len(q.text) > 32768 {
		return luaFailure(l, errors.New("invalid question"))
	}
	props := map[string]map[string]string{}
	required := []string{}
	var schemaErr error
	schema, ok := args.RawGetString("schema").(*lua.LTable)
	if !ok {
		return luaFailure(l, errors.New("session.ask needs a schema table"))
	}
	schema.ForEach(func(k, v lua.LValue) {
		name, spec := lua.LVAsString(k), lua.LVAsString(v)
		kind := strings.TrimSuffix(spec, "?")
		switch kind {
		case "string", "number", "integer", "boolean":
		default:
			schemaErr = fmt.Errorf("unsupported type %q for %s", spec, name)
			return
		}
		props[name] = map[string]string{"type": kind}
		q.fields[name] = spec
		if kind == spec {
			required = append(required, name)
		}
	})
	if schemaErr != nil {
		return luaFailure(l, schemaErr)
	}
	if len(props) == 0 || len(props) > 32 {
		return luaFailure(l, errors.New("schema must have 1 to 32 fields"))
	}
	q.schema, _ = json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	})
	q.timeout = 20 * time.Second
	if n, ok := args.RawGetString("timeout").(lua.LNumber); ok {
		if n <= 0 || n > 60 || math.IsNaN(float64(n)) {
			return luaFailure(l, errors.New("timeout must be between 0 and 60 seconds"))
		}
		q.timeout = time.Duration(float64(n) * float64(time.Second))
	}
	host, ok := e.h.(askHost)
	if !ok {
		return luaFailure(l, errors.New("unavailable"))
	}
	plugin := e.active.name
	wait := e.waiting
	wait.release()
	raw, err := host.AskConversation(wait.parent(), q.target, plugin, q.text, q.schema, q.timeout)
	var answer map[string]any
	if err == nil {
		answer, err = q.validate(raw)
	}
	wait.acquire()
	if err != nil {
		code := err.Error()
		switch code {
		case "unavailable", "busy", "ended", "timeout", "invalid":
			return luaFailure(l, err)
		default:
			l.Push(lua.LNil)
			l.Push(lua.LString("failed"))
			l.Push(lua.LString(code))
			return 3
		}
	}
	l.Push(luaapi.ToLua(l, answer))
	return 1
}

func (q question) validate(raw json.RawMessage) (map[string]any, error) {
	var data map[string]any
	if len(raw) > 64<<10 || json.Unmarshal(raw, &data) != nil || data == nil {
		return nil, errors.New("invalid")
	}
	for name := range data {
		if _, ok := q.fields[name]; !ok {
			return nil, errors.New("invalid")
		}
	}
	for name, spec := range q.fields {
		v, present := data[name]
		kind := strings.TrimSuffix(spec, "?")
		if kind != spec && !present {
			continue
		}
		ok := false
		switch kind {
		case "string":
			_, ok = v.(string)
		case "boolean":
			_, ok = v.(bool)
		case "number":
			_, ok = v.(float64)
		case "integer":
			n, isNumber := v.(float64)
			ok = isNumber && math.Trunc(n) == n
		}
		if !ok {
			return nil, errors.New("invalid")
		}
	}
	return data, nil
}
