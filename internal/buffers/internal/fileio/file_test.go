package fileio

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileValidation(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string][]byte{
		"binary":    {0},
		"invalid":   {0xff},
		"oversized": make([]byte, fileLimit+1),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(path); err == nil {
			t.Errorf("%s should be refused", name)
		}
	}
	if _, err := Read(dir); err == nil {
		t.Error("directory should be refused")
	}
}
