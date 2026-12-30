package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestSessionsAllListsEveryProject(t *testing.T) {
	h := start(t)
	h.srv.workspaces = append(h.srv.workspaces, protocol.WorkspaceView{Name: "other", Pin: "/src/other", LastUsed: time.Now()})
	h.srv.sessions["other"] = []protocol.SessionView{
		{Workspace: "other", Name: "deploy", State: protocol.StateWaiting},
		{Workspace: "other", Name: "old", State: protocol.StateResolved},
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

func TestScreensShowTheLabelNotTheID(t *testing.T) {
	h := start(t)
	h.a.workspaces[0].Label = "work/api"
	h.srv.workspaces[0].Label = "work/api"
	h.a.c = &costServer{fakeClient: h.srv}
	h.press("<CR>")
	for _, cmd := range []string{":sessions all", ":cost all"} {
		h.press(cmd, "<CR>")
		h.a.draw()
		if s := h.screen(); strings.Count(s, "work/api") < 2 || strings.Contains(s, "demo ·") {
			t.Errorf("%s lacks the label in its rows and the command line:\n%s", cmd, s)
		}
	}
	if h.a.title != "work/api" && h.a.title != "◆ work/api" {
		t.Errorf("the terminal title is %q", h.a.title)
	}
}
