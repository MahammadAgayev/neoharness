package tui

import (
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// toastsShown is how many toasts stack at once; older ones stay in
// :messages.
const toastsShown = 3

// toast is a notice about a thread that is not on screen. Toasts float at
// the top right, the newest on top, as Neovim's notifiers do.
type toast struct {
	thread string
	glyph  Span
	body   string
	border tcell.Style
	// life is how long it shows; 0 keeps it while the thread waits for the
	// person and is not on screen. A notice with a life waits while the
	// person types, and its life counts from when it shows, until then.
	life  time.Duration
	shown time.Time
	until time.Time
	// notice is the coordinator's: with until zero it stays until the
	// coordinator is on screen.
	notice bool
	at     time.Time
}

type evRedraw struct{}

func (evRedraw) When() time.Time { return time.Now() }

// toast shows a note about a thread, unless the thread is on screen: then
// the person sees it already. life 0 keeps it while the thread waits.
func (a *App) toast(thread string, glyph Span, body string, border tcell.Style, life time.Duration) {
	if a.windowOf(thread) != nil {
		return
	}
	a.addToast(&toast{thread: thread, glyph: glyph, body: body, border: border}, life)
}

// showNotice shows what a coordinator told the person with notify. One the person must act on stays until they look.
func (a *App) showNotice(e model.Event) {
	if a.windowOf(model.Coordinator) != nil {
		return
	}
	glyph, border, life := Span{"↗", a.th.Run}, a.th.Run, 8*time.Second
	if e.NeedsYou {
		glyph, border, life = Span{"↗", a.th.Wait}, a.th.Wait, 0
	}
	a.addToast(&toast{thread: model.Coordinator, glyph: glyph, body: e.Text, border: border, notice: true}, life)
}

func (a *App) addToast(t *toast, life time.Duration) {
	thread := t.thread
	t.life = life
	// One toast per thread: the newest says where it is now.
	for i, o := range a.toasts {
		if o.thread == thread {
			a.toasts = append(a.toasts[:i], a.toasts[i+1:]...)
			break
		}
	}
	a.toasts = append(a.toasts, t)
	t.at = time.Now()
	a.logMessage(thread+": "+t.body, t.glyph.Style)
}

// toastView turns a thread's change into a toast. Of a quiet thread only a
// question or a permission request does: the coordinator tells the rest.
func (a *App) toastView(old, v model.ThreadView, had bool) {
	toast := func(glyph Span, body string, border tcell.Style, life time.Duration) {
		a.toast(v.Name, glyph, body, border, life)
	}
	switch {
	case v.Quiet && v.State != model.StateWaiting:
	case !had && v.Role == model.RoleThread:
		toast(Span{"+", a.th.Accent}, "opened in "+shortHome(v.Location.String()), a.th.Accent, 4*time.Second)
	case v.State == model.StateWaiting && old.State != model.StateWaiting:
		body := "asks: " + plain(v.Waiting)
		switch {
		case v.Permission != nil:
			body = "needs permission · " + v.Permission.Tool
		case v.Waiting == "paused":
			body = "paused · write to continue"
		}
		toast(Span{"◆", a.th.Wait}, body, a.th.Wait, 0)
	case v.State == model.StateResolved && old.State != model.StateResolved:
		toast(Span{"✓", a.th.Fg3}, "resolved", a.th.Fg3, 4*time.Second)
	case old.State == model.StateResolved && v.State != model.StateResolved:
		// The coordinator brings a thread back by writing to it.
		toast(Span{"↺", a.th.Run}, "reopened", a.th.Run, 4*time.Second)
	}
}

// turnEnded toasts the end of a thread's turn when the hub gives it the
// notice level: the hub decides the level once, and every client draws it.
func (a *App) turnEnded(thread string) {
	body := plain(a.chat(thread).lastText())
	if body == "" {
		body = "finished a turn"
	}
	a.toast(thread, Span{"✓", a.th.Done}, body, a.th.Done, 4*time.Second)
}

// pruneToasts drops toasts whose time is up, and waiting ones whose thread
// no longer waits or is now on screen.
func (a *App) pruneToasts() {
	now := a.now()
	keep := a.toasts[:0]
	for _, t := range a.toasts {
		switch {
		case t.life == 0:
			if a.stillWaits(t) {
				keep = append(keep, t)
			}
		case t.shown.IsZero() || now.Before(t.until):
			keep = append(keep, t)
		}
	}
	a.toasts = keep
}

// shownToasts are the toasts to draw now, the newest last. A notice that
// has not shown yet waits while the person types: in Insert or on the
// command line. What needs the person shows at once, unless it is a row of
// the open board.
func (a *App) shownToasts() []*toast {
	a.pruneToasts()
	typing := a.mode == modeInsert || a.mode == modeCommand
	board := a.boardWin() != nil
	var out []*toast
	for _, t := range a.toasts {
		// The board's row and detail row say it already.
		if board && t.life == 0 && !t.notice {
			continue
		}
		if t.life > 0 && t.shown.IsZero() {
			if typing {
				continue
			}
			t.shown, t.until = a.now(), a.now().Add(t.life)
			a.after(t.life, evRedraw{})
		}
		out = append(out, t)
	}
	return out[max(len(out)-toastsShown, 0):]
}

// toastWidth is the widest a toast gets.
const toastWidth = 56

// drawToasts draws the toasts in boxes at the top right, the newest on top:
// the glyph and the thread on the first row, the text under it.
func (a *App) drawToasts(W, H int) {
	tw := min(toastWidth, W-2*margin)
	if tw < 20 {
		return
	}
	x0, y := W-tw-margin, 1+a.drawBack(W)
	ts := a.shownToasts()
	for i := len(ts) - 1; i >= 0 && y+4 < H; i-- {
		t := ts[i]
		name := t.thread
		a.box(x0, y, tw, 4, "", t.border)
		x := a.put(x0+2, y+1, x0+tw-2, t.glyph.Text+" ", t.glyph.Style)
		a.put(x, y+1, x0+tw-2, name, a.th.Fg)
		a.put(x0+4, y+2, x0+tw-2, truncate(flatten(t.body), tw-6), a.th.Fg2)
		y += 4
	}
}

// stillWaits reports whether a waiting toast's thread still waits and is not
// on screen.
func (a *App) stillWaits(t *toast) bool {
	return a.windowOf(t.thread) == nil && (t.notice || a.threads[t.thread].State == model.StateWaiting)
}

// lastText is the first line of the newest reply in the buffer.
func (b *Buffer) lastText() string {
	for i := len(b.blocks) - 1; i >= 0; i-- {
		if bl := b.blocks[i]; bl.kind == bText {
			line, _, _ := strings.Cut(strings.TrimSpace(bl.text), "\n")
			return line
		}
	}
	return ""
}
