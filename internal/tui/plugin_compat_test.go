package tui

import (
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/gdamore/tcell/v2"
)

type oldPluginClient struct {
	*fakeClient
	err error
}

func (c oldPluginClient) Plugins() (protocol.PluginUI, error) {
	return protocol.PluginUI{Binds: []protocol.PluginBind{{Key: "gZ", Keys: ":help<CR>"}}}, c.err
}

func TestOldServersKeepDefaultMapsAndSuggestRestart(t *testing.T) {
	for _, err := range []error{nil, serverapi.ErrOldServer} {
		h := start(t)
		h.a.c = oldPluginClient{h.srv, err}
		h.a.loadPlugins(false)
		h.a.loadPlugins(false)
		if h.a.binds["<Space>s"] == nil || !strings.Contains(h.a.notice, ":server restart") {
			t.Fatalf("defaults or restart notice missing: %q", h.a.notice)
		}
		if h.a.option("equalalways") != true || len(h.a.messages) != 1 {
			t.Fatalf("default options or one notice missing: %v, %d", h.a.plugins.Options, len(h.a.messages))
		}
	}
}

func TestLegacyHighlightNamesOverrideDefaults(t *testing.T) {
	h := start(t)
	h.a.useInit(`neoharness.hl("Gold", {fg="#ff0000"}); neoharness.hl("Foam", {fg="#00ff00"})`)
	gold, _, _ := h.a.th.Wait.Decompose()
	foam, _, _ := h.a.th.Run.Decompose()
	if gold != tcell.NewRGBColor(255, 0, 0) || foam != tcell.NewRGBColor(0, 255, 0) {
		t.Fatalf("old names did not set theme colors: %v, %v", gold, foam)
	}
}

func TestFastPluginPickerOpensFromInsertAndVisual(t *testing.T) {
	for _, mode := range []string{"i", "v"} {
		h := start(t)
		h.openDemo()
		h.useConfig(`neoharness.bind("gz", function() end, {mode={"n","i"}})`, func(serverapi.Call) protocol.UIReply {
			return protocol.UIReply{Prompt: &protocol.UIPrompt{Title: "pick", Token: "1"}}
		})
		h.press(mode, "gz")
		if h.a.picker == nil || h.a.picker.title != "pick" {
			t.Fatalf("prompt did not open from %s", mode)
		}
	}
}

func TestReconnectDoesNotExecuteStartupCommands(t *testing.T) {
	h := start(t)
	h.openDemo()
	h.press("idraft")
	h.a.setPlugins(protocol.PluginUI{Cmds: []string{"help"}})
	if h.a.mode != modeInsert || h.a.cur.Buf.Kind != KindChat {
		t.Fatalf("reconnect changed buffer or mode: %v, %v", h.a.cur.Buf.Kind, h.a.mode)
	}
}
