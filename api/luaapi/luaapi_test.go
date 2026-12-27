package luaapi

import (
	"reflect"
	"slices"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestValuesCrossBothWays(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	in := map[string]any{"name": "api", "n": 2.0, "ok": true, "list": []any{"a", "b"}, "empty": map[string]any{}}
	if got := ToGo(ToLua(L, in)); !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip = %#v", got)
	}
	type view struct {
		Name string `json:"name"`
	}
	if got := ToGo(ViaJSON(L, view{"api"})); !reflect.DeepEqual(got, map[string]any{"name": "api"}) {
		t.Fatalf("ViaJSON = %#v", got)
	}
}

// TestTableHasEveryName: whatever a side runs, init.lua finds every name,
// the options, json and the modules.
func TestTableHasEveryName(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	var stubbed []string
	var setups []string
	Table(L, map[string]lua.LGFunction{"notify": Noop}, func(name string) lua.LGFunction {
		stubbed = append(stubbed, name)
		return Noop
	}, func(module, key string, _ lua.LValue) { setups = append(setups, module+"."+key) })
	if len(stubbed) != len(Names)-1 || slices.Contains(stubbed, "notify") {
		t.Errorf("stubbed %v", stubbed)
	}
	src := `
local nh = require("neoharness")
assert(nh == neoharness)
for _, f in ipairs({nh.action, nh.bind, nh.call, nh.cmd, nh.defer, nh.hl, nh.notify, nh.on, nh.system,
	nh.unbind, nh.keymap.set, nh.keymap.del, nh.ui.notify, nh.ui.select}) do f() end
assert(type(nh.o) == "table")
assert(nh.json.decode(nh.json.encode({a = 1})).a == 1)
nh.setup({ textwidth = 80 })
require("neoharness.agents").setup({ claude = {} })
require("neoharness.claude").setup({ model = "haiku" })`
	if err := L.DoString(src); err != nil {
		t.Fatal(err)
	}
	if want := []string{"neoharness.textwidth", "neoharness.agents.claude", "neoharness.claude.model"}; !slices.Equal(setups, want) {
		t.Errorf("setups = %v, want %v", setups, want)
	}
}

func TestTableRefusesANameNotListed(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a name not in Names should panic")
		}
	}()
	L := lua.NewState()
	defer L.Close()
	Table(L, map[string]lua.LGFunction{"ui.unknown": Noop}, func(string) lua.LGFunction { return Noop }, nil)
}
