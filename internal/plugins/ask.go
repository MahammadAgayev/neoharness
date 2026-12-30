package plugins

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	lua "github.com/yuin/gopher-lua"
)

type question struct {
	target  protocol.PluginTarget
	text    string
	fields  map[string]string
	schema  []byte
	timeout time.Duration
}

func (e *Engine) luaAsk(l *lua.LState) int {
	if e.waiting == nil || e.waiting.thread != l || e.reading {
		return luaFailure(l, errors.New("session.ask must run in a server plugin action, event or timer"))
	}
	args := l.CheckTable(1)
	q := question{target: e.stateTarget(args), text: optionString(args, "prompt")}
	if q.text == "" || len(q.text) > 32768 {
		return luaFailure(l, errors.New("invalid question"))
	}
	fields, ok := args.RawGetString("schema").(*lua.LTable)
	if !ok {
		return luaFailure(l, errors.New("session.ask needs a schema table"))
	}
	var err error
	if q.fields, q.schema, err = objectSchema(fields, questionTypes); err != nil {
		return luaFailure(l, err)
	}
	if len(q.fields) == 0 || len(q.fields) > 32 {
		return luaFailure(l, errors.New("schema must have 1 to 32 fields"))
	}
	q.timeout = 20 * time.Second
	if n, ok := args.RawGetString("timeout").(lua.LNumber); ok {
		if n <= 0 || n > 60 || math.IsNaN(float64(n)) {
			return luaFailure(l, errors.New("timeout must be between 0 and 60 seconds"))
		}
		q.timeout = time.Duration(float64(n) * float64(time.Second))
	}
	plugin := e.active.name
	wait := e.waiting
	wait.release()
	raw, err := e.h.AskConversation(wait.parent(), q.target, plugin, q.text, q.schema, q.timeout)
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
