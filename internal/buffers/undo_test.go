package buffers

import (
	"runtime"
	"strings"
	"testing"
)

func TestUndoSharesTheLinesThatDidNotChange(t *testing.T) {
	text := strings.Repeat(strings.Repeat("x", 60)+"\n", 10000)
	e := NewEditor("x", text)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range 20 {
		e.SaveUndo()
		e.Remove(Pos{i, 0}, Pos{i, 1})
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	// A copy of the text is 2.4 MB, so 20 of them are 48 MB.
	if kept := int64(after.HeapAlloc) - int64(before.HeapAlloc); kept > 10<<20 {
		t.Fatalf("20 undo steps keep %d MB", kept>>20)
	}
	for range 20 {
		e.UndoChange()
	}
	if e.Text() != text {
		t.Fatal("undo did not give the text back")
	}
}

func TestAnEditNeverWritesIntoAnUndoStep(t *testing.T) {
	for name, edit := range map[string]func(e *Editor){
		"insert":  func(e *Editor) { e.InsertText("Z") },
		"remove":  func(e *Editor) { e.Remove(Pos{0, 0}, Pos{0, 2}) },
		"over":    func(e *Editor) { e.Remove(Pos{0, 1}, Pos{1, 1}) },
		"join":    func(e *Editor) { e.Join() },
		"replace": func(e *Editor) { e.ReplaceRunes('Z', 2) },
		"cut":     func(e *Editor) { e.CutLines(0, 1) },
		"put":     func(e *Editor) { e.Reg = &Register{Text: "Z"}; e.Put(true) },
	} {
		e := NewEditor("x", "abc\ndef\nghi")
		e.Src[0] = append(make([]rune, 0, 64), e.Src[0]...) // room to write in place
		e.SaveUndo()
		edit(e)
		for e.UndoChange() {
		}
		if e.Text() != "abc\ndef\nghi" {
			t.Errorf("undo of %s gave %q", name, e.Text())
		}
	}
}
