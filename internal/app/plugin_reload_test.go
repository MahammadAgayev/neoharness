package app

import (
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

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
	if h.a.ed.Mode != editor.ModeInsert || h.a.ed.Cur.Buf.Kind != buffers.KindChat {
		t.Fatalf("reconnect changed buffer or mode: %v, %v", h.a.ed.Cur.Buf.Kind, h.a.ed.Mode)
	}
}
