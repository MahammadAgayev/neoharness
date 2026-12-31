package markdown

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func load(t *testing.T, src string) *Renderer {
	t.Helper()
	r, err := New(src, func(s string) int { return len(s) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func TestMarksOfALine(t *testing.T) {
	r := load(t, `return { ft = "x", marks = function(lines, width)
	  return { { { col = 1, stop = 99, hl = "Bold" }, { rows = { { { "a", "Fg3" } } } } }, false }
	end }`)
	got, err := r.Marks([]string{"abc", "d"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	m := got[0].Marks
	if len(m) != 2 || m[0].Col != 1 || m[0].Stop != 3 || m[0].Group != "Bold" || m[1].Rows[0][0] != (styled.MarkSpan{Text: "a", Group: "Fg3"}) {
		t.Fatalf("marks = %+v", m)
	}
	if len(got[1].Marks) != 0 {
		t.Fatalf("a line with no marks = %+v", got[1])
	}
}

func TestTheSameListIsTheSameLine(t *testing.T) {
	r := load(t, `local kept = {}
	return { ft = "x", marks = function(lines)
	  local out = {}
	  for i, s in ipairs(lines) do kept[s] = kept[s] or {}; out[i] = kept[s] end
	  return out
	end }`)
	a, _ := r.Marks([]string{"one", "two"}, 10)
	b, _ := r.Marks([]string{"new", "two"}, 10)
	if a[1] != b[1] || a[0] == b[0] {
		t.Fatal("only the changed line should be new")
	}
}

func TestARendererThatFails(t *testing.T) {
	for _, src := range []string{`return 1`, `return { ft = "x" }`, `syntax error`, `return os.getenv("HOME")`} {
		if _, err := New(src, nil); err == nil {
			t.Errorf("%s: want an error", src)
		}
	}
	r := load(t, `return { ft = "x", marks = function(lines) while lines[1] == "loop" do end error("no") end }`)
	for _, line := range []string{"loop", "x"} {
		if _, err := r.Marks([]string{line}, 10); err == nil {
			t.Errorf("%s: want an error", line)
		}
	}
	if _, err := r.Marks([]string{"x"}, 10); err == nil || strings.Contains(err.Error(), "deadline") {
		t.Fatalf("a call after one that ran too long = %v, want its own error", err)
	}
}
