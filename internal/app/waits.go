package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// The waits list is Vim's quickfix list for the person's attention: the
// permissions and failures of this project, oldest first. ]q and
// [q, :cn and :cp walk it; :waits, :copen and <leader>pq show it.

func waitKey(w protocol.Wait) string { return w.Workspace + "\x00" + w.Session + "\x00" + w.ID }

func (a *App) loadWaits() {
	ws, err := a.c.Waits()
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	a.setWaits(ws)
}

// setWaits takes the server's list, and keeps each new wait in :messages.
func (a *App) setWaits(ws []protocol.Wait) {
	old := a.waits
	a.waits = nil
	for _, w := range ws {
		if w.Workspace != a.workspace {
			continue
		}
		a.waits = append(a.waits, w)
		if !slices.ContainsFunc(old, func(o protocol.Wait) bool { return waitKey(o) == waitKey(w) }) {
			_, ink := waitGlyph(a.th, w.Kind)
			a.logMessage(w.Session+": "+string(w.Kind)+" · "+styled.Flatten(w.Text), ink)
		}
	}
	a.followWaits()
}

func (a *App) waitIndex(key string) int {
	return slices.IndexFunc(a.waits, func(w protocol.Wait) bool { return waitKey(w) == key })
}

// nextWait goes n waits on from the last one ]q went to, and opens it.
func (a *App) nextWait(n int) {
	if len(a.waits) == 0 {
		a.notify("nothing waits for you", a.th.Fg3)
		return
	}
	i := a.waitIndex(a.waitAt)
	switch {
	case i < 0 && n > 0:
		i = n - 1
	case i < 0:
		i = len(a.waits) + n
	default:
		i += n
	}
	if i < 0 || i >= len(a.waits) {
		a.notify("no more waits", a.th.Fg3)
		return
	}
	a.jumpWait(i)
}

// jumpWait opens the session of a wait, at its end, where its card is.
func (a *App) jumpWait(i int) {
	w := a.waits[i]
	a.waitAt = waitKey(w)
	a.goSession(w.Workspace, w.Session)
	if a.cur.Buf.Kind != buffers.KindChat || a.cur.Buf.Session != w.Session {
		return
	}
	a.leavePrompt(a.cur)
	a.cur.Follow = true
	// As Vim says it after :cn.
	a.notify(fmt.Sprintf("(%d of %d) %s · %s", i+1, len(a.waits), w.Kind, styled.Flatten(w.Text)), a.th.Fg3)
}

// dismissWait drops a failure from the list; a permission is answered.
func (a *App) dismissWait(key string) {
	i := a.waitIndex(key)
	if i < 0 {
		return
	}
	w := a.waits[i]
	if w.Kind == protocol.WaitPermission {
		a.notify("answer it in its session: <CR> goes there", a.th.Fg3)
		return
	}
	if err := a.c.Dismiss(w.Workspace, w.Session, w.ID); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
}

// waitGlyph is a wait's glyph and the ink of its kind.
func waitGlyph(th *styled.Theme, k protocol.WaitKind) (styled.Span, tcell.Style) {
	if k == protocol.WaitFailed {
		return styled.Span{Text: "✗ ", Style: th.Alert}, th.Alert
	}
	return styled.Span{Text: "◆ ", Style: th.Wait}, th.Wait
}

// openWaits opens the waits list as a picker. It follows the server while it
// is open: a row that goes stays, muted, until the list closes.
func (a *App) openWaits() {
	if len(a.waits) == 0 {
		a.notify("nothing waits for you", a.th.Fg3)
		return
	}
	a.openPicker("waits", func(q string) []pickItem { return fuzzy(a.waitItems(), q) })
	a.picker.waits = true
}

func (a *App) waitItems() []pickItem {
	var items []pickItem
	for _, w := range a.waits {
		glyph, _ := waitGlyph(a.th, w.Kind)
		glyph.Text = strings.TrimSpace(glyph.Text)
		key := waitKey(w)
		items = append(items, pickItem{
			glyph:  glyph,
			label:  w.Session,
			detail: ago(a.now().Sub(w.Since)) + "  " + string(w.Kind) + " · " + styled.Flatten(w.Text),
			wait:   key,
			run: func() {
				if i := a.waitIndex(key); i >= 0 {
					a.jumpWait(i)
				} else {
					a.goSession(w.Workspace, w.Session)
				}
			},
		})
	}
	return items
}

// followWaits brings the open waits list up to the server's.
// The cursor stays on its row.
func (a *App) followWaits() {
	p := a.picker
	if p == nil || !p.waits {
		return
	}
	at := ""
	if p.sel < len(p.items) {
		at = p.items[p.sel].wait
	}
	old := p.items
	p.items = p.source(string(p.text))
	for i, it := range old {
		if !slices.ContainsFunc(p.items, func(n pickItem) bool { return n.wait == it.wait }) {
			it.done = true
			p.items = slices.Insert(p.items, min(i, len(p.items)), it)
		}
	}
	p.all = max(p.all, len(p.items))
	if i := slices.IndexFunc(p.items, func(it pickItem) bool { return it.wait == at }); i >= 0 {
		p.sel = i
	}
	p.sel = min(p.sel, max(len(p.items)-1, 0))
}
