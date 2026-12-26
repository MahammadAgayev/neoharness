package oneline

import "testing"

func TestFirst(t *testing.T) {
	for in, want := range map[string]string{"": "", "  one\ntwo": "one", "one": "one", "\n\none  \n": "one"} {
		if got := First(in); got != want {
			t.Errorf("First(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"a\n b\tc", 10, "a b c"}, {"héllo world", 5, "héllo…"}, {"abc", 3, "abc"}} {
		if got := Cut(c.in, c.n); got != c.want {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
