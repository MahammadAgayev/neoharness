package script

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestTurnContextCanReadTheCurrentGitBranch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", dir)
	if out, err := exec.Command("git", "init", "-b", "review-me", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	e := engine(t, newFake(), `
neoharness.turn.context(function(ctx)
  assert(ctx.project == "demo" and ctx.session == "notes")
  assert(ctx.data_dir == `+strconv.Quote(filepath.Join(dir, "workspaces", "demo"))+`)
  return "Session: " .. ctx.session
end)
neoharness.turn.context(function()
  local result = assert(neoharness.exec({"git", "-C", `+strconv.Quote(dir)+`, "symbolic-ref", "--short", "HEAD"}))
  assert(result.ok, result.stderr)
  return "Git branch: " .. result.stdout:match("%S+")
end)
neoharness.turn.context(function() return nil end)
`)
	got := e.TurnContext(context.Background(), protocol.PluginTarget{Project: "demo", Session: "notes"})
	if !slices.Equal(got, []string{"Session: notes", "Git branch: review-me"}) {
		t.Fatalf("turn context: %q", got)
	}
}

func TestTurnContextSkipsBadResults(t *testing.T) {
	e := engine(t, newFake(), `
neoharness.turn.context(function() error("not available") end)
neoharness.turn.context(function() return string.rep("x", 65537) end)
neoharness.turn.context(function() return "available" end)
`)
	got := e.TurnContext(context.Background(), protocol.PluginTarget{})
	if !slices.Equal(got, []string{"available"}) {
		t.Fatalf("turn context: %q", got)
	}
}

func TestTurnContextStopsAtTheRequestDeadline(t *testing.T) {
	e := engine(t, newFake(), `
neoharness.turn.context(function() return "first" end)
neoharness.turn.context(function() while true do end end)
neoharness.turn.context(function() return "too late" end)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got := e.TurnContext(ctx, protocol.PluginTarget{}); len(got) != 0 {
		t.Fatalf("timed out context: %q", got)
	}
}
