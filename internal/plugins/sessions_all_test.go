package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

type fakeSource struct {
	*fakeServer
	sessions map[string][]protocol.SessionView
}

func (f fakeSource) Sessions(w string) ([]protocol.SessionView, error) { return f.sessions[w], nil }
func (f fakeSource) Workspaces() []protocol.WorkspaceView {
	home, _ := os.UserHomeDir()
	return []protocol.WorkspaceView{
		{Name: "-zoo", Label: "zoo", Pin: "/zoo"},
		{Name: "-ant", Label: "ant", Pin: "/ant"},
		{Name: "-work-api", Label: "work/api", Pin: filepath.Join(home, "work", "api"), LastUsed: time.Now()},
	}
}

func TestSessionsAllListsEveryProjectAndItsSessions(t *testing.T) {
	now := time.Now()
	buf, err := allSessions(fakeSource{newFake(), map[string][]protocol.SessionView{"-work-api": {
		{Name: "builder", State: protocol.StateWaiting, UpdatedAt: now.Add(-5 * time.Minute)},
		{Name: "fix", State: protocol.StateIdle, UpdatedAt: now.Add(-49 * time.Hour)},
		{Name: "old", State: protocol.StateResolved},
	}}}, "-work-api", now)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, row := range buf.Lines {
		for _, s := range row.Spans {
			text.WriteString(s.Text)
		}
		text.WriteString("\n")
	}
	// The one used last is first; the others stay in the order they were made.
	want := "work/api  " + filepath.Join("~", "work", "api") + "\n  %s builder  5m\n  %s fix      2d\n  1 resolved\n\nzoo  /zoo\n\nant  /ant\n"
	if text.String() != want {
		t.Errorf("lines:\n%s\nwant:\n%s", text.String(), want)
	}
	if first := buf.Lines[0].Spans[0]; !first.Bold {
		t.Error("the open project should stand out")
	}
	if row := buf.Lines[1]; row.State != protocol.StateWaiting || row.Spans[0].Field != "glyph" || row.Spans[0].HL != "Wait" {
		t.Errorf("a waiting session's row = %+v", row)
	}
}
