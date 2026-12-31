package app

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// In a Rex tab the TUI reports what the project needs, once for each change.
func TestRexGetsAStatusReportWhenWhatWaitsChanges(t *testing.T) {
	h := start(t)
	var sent []string
	h.a.rex.out = func(b []byte) { sent = append(sent, string(b)) }
	h.openDemo()
	h.a.draw()
	h.setWaits(demoWaits()...)
	h.a.draw()
	h.setWaits(protocol.Wait{Workspace: "demo", Session: "deploy", Kind: protocol.WaitFailed, ID: "failed", Text: "exit 1"})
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

func TestRexReportsUnreadCompletionUntilFocusReturns(t *testing.T) {
	h := start(t)
	var sent []string
	h.a.rex.out = func(b []byte) { sent = append(sent, string(b)) }
	h.openDemo()
	finish := func() {
		e := protocol.Event{Kind: protocol.EventTurnEnd}
		h.a.apply(protocol.Update{Kind: protocol.UpdateEvent, Workspace: "demo", Session: "auth-refactor", Event: &e})
		h.setSession("auth-refactor", func(v *protocol.SessionView) {
			v.State = protocol.StateIdle
			v.Reply = "Fixed the model picker."
		})
		h.a.draw()
	}
	finish()
	if got := sent[len(sent)-1]; !strings.Contains(got, "state=idle") {
		t.Fatalf("a turn completed in focus: got %q, want idle", got)
	}

	h.setSession("auth-refactor", func(v *protocol.SessionView) { v.State = protocol.StateRunning })
	h.a.handle(tcell.NewEventFocus(false))
	finish()
	msg := base64.StdEncoding.EncodeToString([]byte("auth-refactor: Fixed the model picker."))
	if got := sent[len(sent)-1]; !strings.Contains(got, "state=done") || !strings.Contains(got, "msg="+msg) {
		t.Fatalf("a turn completed out of focus: got %q, want done with the reply", got)
	}
	h.setWaits(demoWaits()...)
	if got := sent[len(sent)-1]; !strings.Contains(got, "state=blocked") {
		t.Fatalf("a permission should take priority over done: got %q", got)
	}
	h.setWaits()
	if got := sent[len(sent)-1]; !strings.Contains(got, "state=done") {
		t.Fatalf("the unread completion should still be reported: got %q", got)
	}
	h.a.handle(tcell.NewEventFocus(true))
	h.a.draw()
	if got := sent[len(sent)-1]; !strings.Contains(got, "state=idle") {
		t.Fatalf("returning to the tab should acknowledge done: got %q", got)
	}
}

func TestNoStatusReportOutsideRex(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(demoWaits()...)
	if h.a.rex.out != nil || strings.Contains(h.a.rex.sent, "7501") {
		t.Fatal("nothing is written outside a Rex tab")
	}
}

// Rex drops a report whose message holds a newline, so no control character
// reaches it.
func TestRexStatusMessageHasNoControlCharacters(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.setWaits(protocol.Wait{Workspace: "demo", Session: "api", Kind: protocol.WaitPermission, ID: "p", Text: "Bash: a\nb\x1b]0;x\x07c"})
	r := h.a.rexStatus()
	i := strings.Index(r, "msg=")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(r[i+4:], "\x1b\\"))
	if err != nil || string(raw) != "api: Bash: a b ]0;x c" {
		t.Fatalf("msg = %q, %v", raw, err)
	}
}
