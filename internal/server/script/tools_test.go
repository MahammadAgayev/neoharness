package script

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

func TestAToolTakesOnlyTypesItCanCheck(t *testing.T) {
	e, err := pluginEngine(t, newFake(), `
neoharness.tool{ name = "add", description = "add", args = { a = "number", note = { type = "string?", description = "why" } },
  run = function(_, args) return args.a + 1 end }`)
	if err != nil {
		t.Fatal(err)
	}
	tools, target := e.Tools(), protocol.PluginTarget{Project: "demo", Session: "api"}
	if len(tools) != 1 || !strings.Contains(string(tools[0].Schema), `"note":{"description":"why","type":"string"}`) ||
		!strings.Contains(string(tools[0].Schema), `"required":["a"]`) {
		t.Fatalf("tools = %+v", tools)
	}
	if got, err := e.CallTool(t.Context(), target, "add", map[string]any{"a": 1.0}); err != nil || got != 2.0 {
		t.Fatalf("add = %v, %v", got, err)
	}
	if _, err := e.CallTool(t.Context(), target, "add", map[string]any{}); err == nil || !strings.Contains(err.Error(), "needs a") {
		t.Fatalf("a missing argument gave %v", err)
	}

	_, err = pluginEngine(t, newFake(), `
neoharness.tool{ name = "count", description = "count", args = { n = "integer" }, run = function() end }`)
	if err == nil || !strings.Contains(err.Error(), `unsupported type "integer" for n`) {
		t.Fatalf("an integer tool argument gave %v", err)
	}
}

func TestAQuestionTakesIntegerAndChecksIt(t *testing.T) {
	f := &askingServer{newFake(), make(chan protocol.PluginTarget, 1), make(chan json.RawMessage, 1)}
	e, err := pluginEngine(t, f, `
neoharness.action{ name = "ask", run = function()
  local a, err = neoharness.session.ask{ prompt = "how many?", schema = { n = "integer" } }
  return a and a.n or err
end }`)
	if err != nil {
		t.Fatal(err)
	}
	for answer, want := range map[string]any{`{"n":3}`: 3.0, `{"n":1.5}`: "invalid"} {
		f.answer <- json.RawMessage(answer)
		go func() { <-f.started }()
		got, err := e.Call(Ctx{Project: "demo", Session: "api"}, "ask", nil)
		if err != nil || got != want {
			t.Errorf("answer %s: got %v, %v; want %v", answer, got, err, want)
		}
	}
}
