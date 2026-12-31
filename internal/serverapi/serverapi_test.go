package serverapi

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestACallToAServerThatHangsEnds(t *testing.T) {
	// A unix socket's path is short, and t.TempDir's can be too long.
	dir, err := os.MkdirTemp("", "nh")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	was := answerIn
	answerIn = 50 * time.Millisecond
	defer func() { answerIn = was }()
	if err := New(path).Stop("demo", "main"); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("a call to a server that hangs = %v", err)
	}
}
