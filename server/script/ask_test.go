package script

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
)

type askingHub struct {
	*fakeHub
	started chan model.PluginTarget
	answer  chan json.RawMessage
}

func (f *askingHub) AskConversation(ctx context.Context, target model.PluginTarget, _, _ string, _ json.RawMessage, _ time.Duration) (json.RawMessage, error) {
	f.started <- target
	select {
	case answer := <-f.answer:
		return answer, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestProgressPluginAwaitsWithoutHoldingTheLuaRuntime(t *testing.T) {
	f := &askingHub{newFake(), make(chan model.PluginTarget, 1), make(chan json.RawMessage, 1)}
	e, err := New(f, t.Logf, "", Source{"init.lua", `
		neoharness.use("progress", {every = false})
		neoharness.action{ name = "ping", run = function() return "pong" end }
	`})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	result := make(chan any, 1)
	go func() {
		v, err := e.Call(Ctx{Project: "demo", Session: "api"}, "progress", nil)
		if err != nil {
			result <- err
		} else {
			result <- v
		}
	}()
	select {
	case target := <-f.started:
		if target.Project != "demo" || target.Session != "api" {
			t.Fatalf("question target = %+v", target)
		}
	case err := <-result:
		t.Fatalf("progress finished before the adapter answered: %v", err)
	case <-time.After(time.Second):
		t.Fatal("progress did not call the adapter")
	}
	if v, err := e.Call(Ctx{}, "ping", nil); err != nil || v != "pong" {
		t.Fatalf("another action did not run during the question: %v %v", v, err)
	}
	f.answer <- json.RawMessage(`{"percent":45,"left":"run tests"}`)
	select {
	case v := <-result:
		if v != "~45% · run tests" {
			t.Fatalf("progress = %v", v)
		}
	case <-time.After(time.Second):
		t.Fatal("progress did not resume")
	}
}

func TestPluginCanWaitInsidePcall(t *testing.T) {
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins")
	if err := os.Mkdir(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	src := `
		neoharness.action{ name = "check", run = function()
			local ok, answer, err = pcall(function()
				return neoharness.session.ask{prompt = "Ready?", schema = {ready = "boolean"}}
			end)
			assert(ok and answer, err or answer)
			return answer.ready
		end }
	`
	if err := os.WriteFile(filepath.Join(plugins, "check.lua"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &askingHub{newFake(), make(chan model.PluginTarget, 1), make(chan json.RawMessage, 1)}
	e, err := New(f, t.Logf, dir, Source{"init.lua", `neoharness.use("check")`})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	f.answer <- json.RawMessage(`{"ready":true}`)
	if got, err := e.Call(Ctx{}, "check", nil); err != nil || got != true {
		t.Fatalf("pcall returned %v, %v", got, err)
	}
}

func TestLuaExecAndJSONReturnResultsWithoutRaising(t *testing.T) {
	e := engine(t, newFake(), `
local nh = require("neoharness")
nh.action { name = "check", run = function()
  local ok, result = pcall(nh.exec, {"printf", "%s", "hello"})
  assert(ok and result.ok and result.stdout == "hello")
  local value, err = nh.json.decode("{bad")
  assert(value == nil and type(err) == "string")
  local x = {}; x.self = x
  value, err = nh.json.encode(x)
  assert(value == nil and type(err) == "string")
  value, err = nh.call("missing")
  assert(value == nil and type(err) == "string")
  return result.stdout
end }`)
	if got, err := e.Call(Ctx{}, "check", nil); err != nil || got != "hello" {
		t.Fatalf("action returned %v, %v", got, err)
	}
}
