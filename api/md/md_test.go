package md

import "testing"

func TestHeading(t *testing.T) {
	for _, c := range []struct {
		line  string
		level int
		text  string
	}{
		{"# Title", 1, "Title"},
		{"###### Six", 6, "Six"},
		{"####### Seven", 0, ""},
		{"#hashtag", 0, ""},
		{"#", 1, ""},
		{"   ## Indented", 2, "Indented"},
		{"    # Code", 0, ""},
		{"## Closed ##", 2, "Closed"},
		{"## C#", 2, "C#"},
		{"# ##", 1, ""},
		{"plain", 0, ""},
	} {
		if level, text := Heading(c.line); level != c.level || text != c.text {
			t.Errorf("Heading(%q) = %d %q, want %d %q", c.line, level, text, c.level, c.text)
		}
	}
}

func TestOpensAndCloses(t *testing.T) {
	for _, c := range []struct {
		line, mark, info string
		ok               bool
	}{
		{"```go", "```", "go", true},
		{"~~~~ sh -x", "~~~~", "sh -x", true},
		{"   ```", "```", "", true},
		{"    ```", "", "", false},
		{"``", "", "", false},
		{"``` a`b", "", "", false},
	} {
		if mark, info, ok := Opens(c.line); mark != c.mark || info != c.info || ok != c.ok {
			t.Errorf("Opens(%q) = %q %q %v", c.line, mark, info, ok)
		}
	}
	for _, c := range []struct {
		line, mark string
		want       bool
	}{
		{"```", "```", true},
		{"`````", "```", true},
		{"``", "```", false},
		{"~~~", "```", false},
		{"``` go", "```", false},
		{"  ~~~~  ", "~~~~", true},
	} {
		if got := Closes(c.line, c.mark); got != c.want {
			t.Errorf("Closes(%q, %q) = %v", c.line, c.mark, got)
		}
	}
}

func TestFence(t *testing.T) {
	lines := []string{"# a", "~~~", "# not a heading", "```", "still code", "~~~", "# b"}
	want := []bool{false, true, true, true, true, true, false}
	var f Fence
	for i, l := range lines {
		if got := f.Next(l); got != want[i] {
			t.Errorf("line %d %q: code = %v, want %v", i, l, got, want[i])
		}
	}
	if f.Open() {
		t.Error("the block should be closed")
	}
}
