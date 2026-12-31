package scripting

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

type fakeServer struct {
	Server
	sent string
}

func (f *fakeServer) Workspaces() []protocol.WorkspaceView {
	return []protocol.WorkspaceView{{Name: "-src-demo", Label: "demo"}}
}

func (f *fakeServer) Send(project, _, session, text string, _ ...[]byte) error {
	f.sent = project + "/" + session + ": " + text
	return nil
}

// The API works with no Lua, as the shell uses it.
func TestAnActionChecksItsArgumentsAndRuns(t *testing.T) {
	f := &fakeServer{}
	a := New(f)
	send := func(c Ctx, args map[string]any) error {
		_, err := a.Call(c, "session.send", args)
		return err
	}
	if err := send(Ctx{Session: "main"}, map[string]any{"project": "demo", "text": "hi"}); err != nil || f.sent != "-src-demo/main: hi" {
		t.Errorf("sent %q, %v", f.sent, err)
	}
	for want, err := range map[string]error{
		"needs text": send(Ctx{Project: "demo", Session: "main"}, nil),
		"no session": send(Ctx{Project: "demo"}, map[string]any{"text": "hi"}),
		"no project": send(Ctx{}, map[string]any{"text": "hi"}),
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	if _, err := a.Call(Ctx{}, "no.such", nil); err == nil {
		t.Error("an unknown action ran")
	}
}

func TestABufferNeedsANameAndLines(t *testing.T) {
	for _, buf := range []protocol.UIBuffer{{Name: "x"}, {Name: "a b", Lines: []protocol.UILine{}}} {
		if _, err := OpenBuffer(buf); err == nil {
			t.Errorf("%+v opened", buf)
		}
	}
	e, err := OpenBuffer(protocol.UIBuffer{Name: "x", Lines: make([]protocol.UILine, MaxBufferLines+1)})
	if err != nil || len(e.Buffer.Lines) != MaxBufferLines {
		t.Errorf("a long buffer: %v", err)
	}
}
