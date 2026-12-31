package options

import (
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Every option shows a value, so :setlocal never lists one it cannot show.
func TestEveryLocalOptionShowsAValue(t *testing.T) {
	for _, o := range All {
		if _, ok := Value(protocol.WorkspaceView{}, o.Name); !ok {
			t.Errorf("Value has no %s", o.Name)
		}
		if o.Help == "" {
			t.Errorf("%s has no help", o.Name)
		}
	}
}

func TestLocalOptionCheck(t *testing.T) {
	for _, c := range []struct {
		name, v string
		ok      bool
	}{
		{"auto_compact", "90", true},
		{"auto_compact", "101", false},
		{"auto_compact", "-1", false},
		{"textwidth", "200", true},
		{"textwidth", "wide", false},
		{"textwidth", "", true},
		{"agent", "fast", true},
	} {
		o, err := Named(c.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := o.Check(c.v); (err == nil) != c.ok {
			t.Errorf("%s=%q: %v", c.name, c.v, err)
		}
	}
	if _, err := Named("nope"); err == nil {
		t.Error("an unknown option is found")
	}
}
