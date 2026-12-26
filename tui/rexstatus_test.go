package tui

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// In a Rex tab the TUI reports what the project needs, once for each change.
func TestRexGetsAStatusReportWhenWhatWaitsChanges(t *testing.T) {
	h := start(t)
	var sent []string
	h.a.rexOut = func(b []byte) { sent = append(sent, string(b)) }
	h.openDemo()
	h.a.draw()
	h.setWaits(demoWaits()...)
	h.a.draw()
	h.setWaits(model.Wait{Workspace: "demo", Session: "deploy", Kind: model.WaitFailed, ID: "failed", Text: "exit 1"})
	h.setWaits()
	if len(sent) != 4 {
		t.Fatalf("one report for each change, got %q", sent)
	}
	msg := base64.StdEncoding.EncodeToString([]byte("2 wait: api-tests: Bash: go test ./..."))
	want := []string{
		"\x1b]7501;state=working:app=neoharness\x1b\\",
		"\x1b]7501;state=blocked:kind=permission:app=neoharness:msg=" + msg + "\x1b\\",
		"\x1b]7501;state=error:app=neoharness:msg=" + base64.StdEncoding.EncodeToString([]byte("deploy: exit 1")) + "\x1b\\",
		"\x1b]7501;state=working:app=neoharness\x1b\\",
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Fatalf("report %d = %q, want %q", i, sent[i], want[i])
		}
	}
}

func TestNoStatusReportOutsideRex(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(demoWaits()...)
	if h.a.rexOut != nil || strings.Contains(h.a.rexSent, "7501") {
		t.Fatal("nothing is written outside a Rex tab")
	}
}

// Rex drops a report whose message holds a newline, so no control character
// reaches it.
func TestRexStatusMessageHasNoControlCharacters(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(model.Wait{Workspace: "demo", Session: "api", Kind: model.WaitPermission, ID: "p", Text: "Bash: a\nb\x1b]0;x\x07c"})
	r := h.a.rexStatus()
	i := strings.Index(r, "msg=")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(r[i+4:], "\x1b\\"))
	if err != nil || string(raw) != "api: Bash: a b ]0;x c" {
		t.Fatalf("msg = %q, %v", raw, err)
	}
}
