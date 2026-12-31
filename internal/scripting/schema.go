package scripting

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The types of a tool's arguments and of a question's fields. actionargs.Check
// only checks that an argument is there, so a tool takes no type it cannot
// check; a question also takes integer, which its answer is checked for.
var (
	ToolTypes     = []string{"string", "boolean", "number"}
	QuestionTypes = append(slices.Clone(ToolTypes), "integer")
)

// Field is one value of a schema. A type that ends in ? may be left out.
type Field struct{ Type, Help string }

// Schema is the JSON schema of an object with these fields, and the type of
// each.
func Schema(fields map[string]Field, types []string) (kinds map[string]string, schema []byte, err error) {
	kinds, props, required := map[string]string{}, map[string]map[string]string{}, []string{}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		f := fields[key]
		base := strings.TrimSuffix(f.Type, "?")
		if !slices.Contains(types, base) {
			return nil, nil, fmt.Errorf("unsupported type %q for %s", f.Type, key)
		}
		kinds[key], props[key] = f.Type, map[string]string{"type": base}
		if f.Help != "" {
			props[key]["description"] = f.Help
		}
		if base == f.Type {
			required = append(required, key)
		}
	}
	schema, err = json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	})
	return kinds, schema, err
}
