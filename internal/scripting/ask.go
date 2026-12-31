package scripting

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Question is what a plugin asks a session outside its chat. The answer has
// the fields it names.
type Question struct {
	target  protocol.PluginTarget
	text    string
	kinds   map[string]string
	schema  []byte
	timeout time.Duration
}

// NewQuestion checks a question. seconds is how long the answer may take, nil
// for the default.
func NewQuestion(at protocol.PluginTarget, text string, fields map[string]Field, seconds *float64) (Question, error) {
	q := Question{target: at, text: text, timeout: 20 * time.Second}
	if text == "" || len(text) > 32768 {
		return q, errors.New("invalid question")
	}
	if fields == nil {
		return q, errors.New("session.ask needs a schema table")
	}
	var err error
	if q.kinds, q.schema, err = Schema(fields, QuestionTypes); err != nil {
		return q, err
	}
	if len(q.kinds) == 0 || len(q.kinds) > 32 {
		return q, errors.New("schema must have 1 to 32 fields")
	}
	if seconds != nil {
		if n := *seconds; n <= 0 || n > 60 || math.IsNaN(n) {
			return q, errors.New("timeout must be between 0 and 60 seconds")
		}
		q.timeout = time.Duration(*seconds * float64(time.Second))
	}
	return q, nil
}

// Ask puts the question to the session and waits for the answer.
func (a *API) Ask(ctx context.Context, plugin string, q Question) (map[string]any, error) {
	raw, err := a.h.AskConversation(ctx, q.target, plugin, q.text, q.schema, q.timeout)
	if err != nil {
		return nil, err
	}
	return q.answer(raw)
}

// answer checks that the session gave the fields asked for.
func (q Question) answer(raw json.RawMessage) (map[string]any, error) {
	var data map[string]any
	if len(raw) > 64<<10 || json.Unmarshal(raw, &data) != nil || data == nil {
		return nil, errors.New("invalid")
	}
	for name := range data {
		if _, ok := q.kinds[name]; !ok {
			return nil, errors.New("invalid")
		}
	}
	for name, spec := range q.kinds {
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
