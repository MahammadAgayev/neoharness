// Package actionargs parses and checks arguments shared by the CLI, TUI, and scripts.
package actionargs

import (
	"fmt"
	"strconv"
	"strings"
)

// Parse reads KEY=VALUE words, as `neoharness do` and :do take them,
// typed by the action's Args.
func Parse(words []string, types map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok {
			return nil, fmt.Errorf("%q is not KEY=VALUE", w)
		}
		switch strings.TrimSuffix(types[k], "?") {
		case "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("%s is a number, not %q", k, v)
			}
			out[k] = n
		case "boolean":
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, fmt.Errorf("%s is true or false, not %q", k, v)
			}
			out[k] = b
		default:
			out[k] = v
		}
	}
	return out, nil
}

// Check says which argument an action needs and did not get.
func Check(name string, types map[string]string, args map[string]any) error {
	for k, t := range types {
		if _, ok := args[k]; !ok && !strings.HasSuffix(t, "?") {
			return fmt.Errorf("%s needs %s", name, k)
		}
	}
	return nil
}
