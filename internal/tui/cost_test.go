package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// costServer is the fake server with a cost to add up.
type costServer struct {
	*fakeClient
	asked []string
}

func (s *costServer) Cost(workspace string) (protocol.CostReport, error) {
	s.asked = append(s.asked, workspace)
	days := make([]protocol.CostPart, 14)
	for i := range days {
		days[i] = protocol.CostPart{Name: time.Now().AddDate(0, 0, i-13).Format("2006-01-02")}
	}
	days[13].Cost, days[10].Cost = 1.5, 3
	sp := protocol.CostReport{
		Total: 24.75, Today: 1.5, Since: time.Now().AddDate(0, 0, -13), Days: days,
		Sessions: []protocol.CostPart{{Workspace: "demo", Name: "api-tests", Cost: 12.5}, {Workspace: "demo", Name: "main", Cost: 9.25}},
		Models:   []protocol.CostPart{{Name: "claude-opus-5-5", Cost: 19.5}},
		Top:      []protocol.TurnCost{{At: time.Now(), Workspace: "demo", Session: "api-tests", Model: "claude-opus-5-5", Cost: 1.42}},
	}
	if workspace == "" {
		sp.Workspaces = []protocol.CostPart{{Name: "demo", Cost: 24.75}}
	}
	return sp, nil
}

func TestCostShowsTheCostAndOpensASession(t *testing.T) {
	h := start(t)
	sh := &costServer{fakeClient: h.srv}
	h.a.c = sh
	h.press("<CR>")
	h.press(":cost", "<CR>")
	b := h.a.cur.Buf
	if b.Kind != KindCost || b.Workspace != "demo" || sh.asked[0] != "demo" {
		t.Fatalf("buffer %v %q, asked %q", b.Kind, b.Workspace, sh.asked)
	}
	screen := h.screen()
	for _, want := range []string{"$24.75 in all", "$1.50 today", "$4.50 last 14 days", "by session", "api-tests", "$12.50", "opus-5-5", "turns that cost the most"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "by project") {
		t.Fatal("one workspace has no breakdown by project")
	}
	// <CR> on the costliest turn, the last row that opens a session, opens it.
	for i, l := range b.Lines(120, h.a.th, 0) {
		if strings.HasPrefix(l.Item, costRow) {
			h.a.cur.Cur = i
		}
	}
	h.press("<CR>")
	if h.a.cur.Buf.Kind != KindChat || h.a.cur.Buf.Session != "api-tests" {
		t.Fatalf("<CR> on a turn should open api-tests; got %q", h.a.cur.Buf.Name)
	}

	h.press(":cost all", "<CR>")
	if sh.asked[1] != "" || !strings.Contains(h.screen(), "by project") || !strings.Contains(h.screen(), "cost of every project") {
		t.Fatalf(":cost all should show every workspace:\n%s", h.screen())
	}
}
