package app

import (
	"fmt"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// host is the App as its editor sees it.
type host struct{ a *App }

func (h host) KeyFirst(k string) bool {
	a := h.a
	back := a.keyAfterAway()
	if run := a.confirm; run != nil {
		a.confirm = nil
		a.notice = ""
		if k == "y" {
			run()
		}
		return true
	}
	insert := a.ed.Mode == editor.ModeInsert
	if !back && a.ed.Keys.RecordInto == 0 && (a.ed.Idle() && (k == "q" || k == "<Esc>") || insert && k == "<Esc>") {
		return a.closeWidgets(a.ed.Cur) && !insert
	}
	return false
}

func (h host) ModeKey(k string, ev *tcell.EventKey) {
	if h.a.ed.Mode == editor.ModePicker {
		h.a.pickerKey(k, ev)
		return
	}
	h.a.cmdKey(k, ev)
}

func (h host) KeyTimeout(d time.Duration, seq int) {
	time.AfterFunc(d, func() { h.a.s.Post(evKeyTimeout{seq}) })
}

func (h host) Notify(text string, st tcell.Style) { h.a.notify(text, st) }

func (h host) Copy(text string) error {
	h.a.s.SetClipboard(text)
	if h.a.copyLocal != nil {
		if err := h.a.copyLocal(text); err != nil {
			return fmt.Errorf("pbcopy: %w", err)
		}
	}
	return nil
}

func (h host) TextWidth() int {
	p, _ := h.a.srv.project()
	return p.TextWidth
}

func (h host) EqualAlways() bool { return h.a.option("equalalways") }

func (h host) MayWrite(b *buffers.Buffer) bool {
	a := h.a
	if v := a.srv.sessions[b.Session]; v.State == protocol.StateResolved {
		a.notify(v.Name+" is resolved · :reopen to write to it", a.th.Fg3)
		return false
	}
	a.fetchCompletions(b, "")
	return true
}

func (h host) Typed()                         { h.a.updateMenu() }
func (h host) MenuKey(k string) bool          { return h.a.menuKey(k) }
func (h host) Send()                          { h.a.send() }
func (h host) TakeBack(w *editor.Window) bool { return h.a.takeBack(w) }
func (h host) StopTurn(session string)        { h.a.stopTurn(session) }
func (h host) DiffTake()                      { h.a.diffTake() }
