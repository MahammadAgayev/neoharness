package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestSessionsAllListsEveryProject(t *testing.T) {
	h := start(t)
	h.hub.workspaces = append(h.hub.workspaces, model.WorkspaceView{Name: "other", Pin: "/src/other", LastUsed: time.Now()})
	h.hub.threads["other"] = []model.ThreadView{
		{Workspace: "other", Name: "deploy", State: model.StateWaiting},
		{Workspace: "other", Name: "old", State: model.StateResolved},
	}
	h.press("<CR>")
	h.press(":sessions all", "<CR>")
	if h.a.cur.Buf.Kind != KindAllSessions {
		t.Fatalf(":sessions all opened %v", h.a.cur.Buf.Kind)
	}
	screen := h.screen()
	for _, want := range []string{"every session", "other  /src/other", "◆ deploy", "1 resolved", "demo  /src/demo", "auth-refactor"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Index(screen, "other  /src") > strings.Index(screen, "demo  /src") {
		t.Fatalf("the project used last should come first:\n%s", screen)
	}
	// Read-only: <CR> opens nothing.
	h.press("<CR>")
	if h.a.cur.Buf.Kind != KindAllSessions {
		t.Fatalf("<CR> left the list for %v", h.a.cur.Buf.Kind)
	}
}
