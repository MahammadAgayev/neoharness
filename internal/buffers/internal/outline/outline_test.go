package outline

import "testing"

func TestHeadingLevel(t *testing.T) {
	for _, c := range []struct {
		line  string
		level int
	}{
		{"# Title", 1},
		{"###### Six", 6},
		{"####### Seven", 0},
		{"#hashtag", 0},
		{"#", 1},
		{"   ## Indented", 2},
		{"    # Code", 0},
		{"## Closed ##", 2},
		{"## C#", 2},
		{"# ##", 1},
		{"plain", 0},
	} {
		if level := HeadingLevel(c.line); level != c.level {
			t.Errorf("HeadingLevel(%q) = %d, want %d", c.line, level, c.level)
		}
	}
}

func TestOpensAndCloses(t *testing.T) {
	for _, c := range []struct {
		line, mark string
	}{
		{"```go", "```"},
		{"~~~~ sh -x", "~~~~"},
		{"   ```", "```"},
		{"    ```", ""},
		{"``", ""},
		{"``` a`b", ""},
	} {
		if mark := fenceStart(c.line); mark != c.mark {
			t.Errorf("fenceStart(%q) = %q, want %q", c.line, mark, c.mark)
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
		if got := fenceEnd(c.line, c.mark); got != c.want {
			t.Errorf("fenceEnd(%q, %q) = %v, want %v", c.line, c.mark, got, c.want)
		}
	}
}

func TestFence(t *testing.T) {
	lines := []string{"# a", "~~~", "# not a heading", "```", "still code", "~~~", "# b"}
	wantCode := []bool{false, true, true, true, true, true, false}
	wantFence := []bool{false, true, false, false, false, true, false}
	var f Fence
	for i, l := range lines {
		if code, fence := f.Next(l); code != wantCode[i] || fence != wantFence[i] {
			t.Errorf("line %d %q: (code, fence) = (%v, %v), want (%v, %v)", i, l, code, fence, wantCode[i], wantFence[i])
		}
	}
}
