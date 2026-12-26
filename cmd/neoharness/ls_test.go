package main

import (
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

func TestLsShowsEveryProjectAndItsSessions(t *testing.T) {
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	home := "/Users/me"
	ws := []model.WorkspaceView{
		{Name: "ops", Pin: "/srv/ops", LastUsed: now.Add(-3 * 24 * time.Hour)},
		{Name: "neoharness", Pin: "/Users/me/src/neoharness", LastUsed: now},
	}
	sessions := map[string][]model.SessionView{
		"neoharness": {
			{Name: "coordinator", Role: model.RoleCoordinator, State: model.StateIdle, UpdatedAt: now.Add(-2 * time.Hour)},
			{Name: "todov2", State: model.StateRunning, UpdatedAt: now.Add(-20 * time.Second)},
			{Name: "api", State: model.StateWaiting, Waiting: "which one?", UpdatedAt: now.Add(-5 * time.Minute)},
			{Name: "old", State: model.StateResolved},
			{Name: "older", State: model.StateResolved},
		},
		"ops": {{Name: "main", State: model.StateIdle, UpdatedAt: now.Add(-3 * 24 * time.Hour)}},
	}
	var b strings.Builder
	listSessions(&b, ws, sessions, home, now)
	want := `neoharness  ~/src/neoharness
  coordinator  idle     2h
  todov2       running  now
  api          waiting  5m  which one?
  2 resolved

ops  /srv/ops
  main  idle  3d
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestLsWithNoProjectSaysSo(t *testing.T) {
	var b strings.Builder
	listSessions(&b, nil, nil, "/Users/me", time.Now())
	if b.String() != "no projects yet\n" {
		t.Fatalf("got %q", b.String())
	}
}
