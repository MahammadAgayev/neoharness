package model

import "testing"

// Every option shows a value, so :setlocal never lists one it cannot show.
func TestEveryLocalOptionShowsAValue(t *testing.T) {
	for _, o := range LocalOptions {
		if _, ok := (WorkspaceView{}).Local(o.Name); !ok {
			t.Errorf("WorkspaceView.Local has no %s", o.Name)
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
		{"reopen_compact", "ask", true},
		{"reopen_compact", "never", false},
		{"auto_compact", "90", true},
		{"auto_compact", "101", false},
		{"auto_compact", "-1", false},
		{"textwidth", "200", true},
		{"textwidth", "wide", false},
		{"textwidth", "", true},
		{"sessions", "fast", true},
	} {
		o, err := LocalOptionNamed(c.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := o.Check(c.v); (err == nil) != c.ok {
			t.Errorf("%s=%q: %v", c.name, c.v, err)
		}
	}
	if _, err := LocalOptionNamed("nope"); err == nil {
		t.Error("an unknown option is found")
	}
}
