package app

import (
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
)

// doubleClick is the most time between two clicks on one cell that make a
// double click; the terminal sends only presses and releases.
const doubleClick = 400 * time.Millisecond

// wheelLines is how far one wheel step moves.
const wheelLines = 3

// dragScrollEvery is how often a selection held past the edge of its window
// takes one more row.
const dragScrollEvery = 50 * time.Millisecond

// rowEnd is a column past the end of any row; clampCol brings it back.
const rowEnd = 1 << 20

// mouseDrag is the left button held down since a press on text.
type mouseDrag struct {
	w      *Window
	buf    *buffers.Buffer
	prompt bool
	// line and col are the row and column of the press, x and y the cell
	// the pointer was last on.
	line, col, x, y int
	// on says the pointer moved, so there is a selection.
	on bool
	// timed says a timer runs to scroll.
	timed bool
}

// mouse handles a click, a drag or a wheel step. A click focuses the window
// under it and puts the cursor there; a double click is <CR> on a row that
// opens something, and selects a word elsewhere; a triple click selects a
// line. A drag selects. A selection is copied when the button goes up. The
// wheel scrolls the window under the pointer.
func (a *App) mouse(ev *tcell.EventMouse) {
	btn := ev.Buttons()
	x, y := ev.Position()
	pressed := false
	// A wheel step says nothing about the button a drag holds down.
	if btn&(tcell.WheelUp|tcell.WheelDown|tcell.WheelLeft|tcell.WheelRight) == 0 {
		was := a.mouseDown
		a.mouseDown = btn&tcell.Button1 != 0
		if was && a.mouseDown {
			a.dragTo(x, y)
			return
		}
		if was {
			a.drop()
			return
		}
		pressed = a.mouseDown
	}
	if a.picker != nil {
		a.pickerMouse(btn, x, y, pressed)
		return
	}
	if a.ed.mode == modeCommand {
		return
	}
	w := a.windowAt(x, y)
	if w == nil {
		return
	}
	switch {
	case btn&tcell.WheelUp != 0:
		a.wheel(w, -wheelLines)
	case btn&tcell.WheelDown != 0:
		a.wheel(w, wheelLines)
	case pressed:
		// The next key is for the place clicked, not for an operator typed before.
		a.ed.keys.op, a.ed.keys.opCount, a.ed.keys.count = 0, 0, 0
		a.click(w, x, y, ev.When())
	}
}

func (a *App) windowAt(x, y int) *Window {
	for _, w := range a.ed.root.windows() {
		if w.rect.Contains(x, y) {
			return w
		}
	}
	return nil
}

// normal leaves Insert or Visual in the window with focus, as <Esc> does.
// The first <Esc> can close only the completion menu.
func (a *App) normal() {
	for i := 0; i < 2 && a.ed.mode != modeNormal; i++ {
		a.ed.key(keyEvent("<Esc>"))
	}
}

// wheel scrolls a window. What you type or select stays: only Insert in a
// file ends, as its cursor cannot leave the view.
func (a *App) wheel(w *Window, d int) {
	if w == a.ed.cur && a.ed.mode == modeInsert && w.Buf.Edit() != nil {
		a.normal()
	}
	a.scroll(w, d)
	if a.drag != nil && a.drag.on && a.holds(a.drag) {
		a.extend()
	}
}

// scroll moves the view of w by d rows, and its cursor only as far as it
// must to stay in the view.
func (a *App) scroll(w *Window, d int) {
	n, h := w.displayLines(a.ed.textWidth(w), a.th, a.ed.spin).len(), w.textH
	if h < 1 || n <= h {
		return
	}
	end := n - h
	w.Top = max(min(w.Top+d, end), 0)
	lo, hi, off := 0, n-1, min(scrollOff, h/2)
	if w.Top > 0 {
		lo = w.Top + off
	}
	if w.Top < end {
		hi = w.Top + h - off - 1
	}
	cur := &w.Cur
	if w.inPrompt {
		cur = &w.chatCur
	}
	*cur = max(min(*cur, hi), lo)
	// A chat back at its end follows it again.
	w.Follow = w.Top == end && (w.Buf.Prompt() != nil || *cur == n-1)
	if !w.inPrompt {
		a.ed.clampCol(w)
	}
}

func (a *App) click(w *Window, x, y int, when time.Time) {
	if x != a.lastClickX || y != a.lastClickY || when.Sub(a.lastClick) >= doubleClick || a.clicks == 3 {
		a.clicks = 0
	}
	a.clicks++
	a.lastClick, a.lastClickX, a.lastClickY = when, x, y
	a.drag = nil
	a.normal()
	a.ed.cur = w
	w.byMouse = true
	r := w.rect
	row := y - r.Y - chromeRows
	switch {
	case y == r.Y+r.H-1:
		// The status line only focuses.
	case row < w.textH:
		li := w.lineAt(row)
		if li < 0 {
			return
		}
		a.ed.leavePrompt(w)
		a.ed.moveTo(w, li)
		w.Col = x - r.X - railWidth(w)
		a.ed.clampCol(w)
		if a.clicks > 1 && a.opens(w) {
			if a.clicks == 2 {
				a.enter()
			}
			return
		}
		a.drag = &mouseDrag{w: w, buf: w.Buf, line: li, col: w.Col, x: x, y: y}
		a.selectClicked()
	case w.Buf.Prompt() != nil:
		a.clickPrompt(w, x, y)
	}
}

// clickPrompt starts Insert at the character under the pointer.
func (a *App) clickPrompt(w *Window, x, y int) {
	a.ed.insert('i')
	row, p := y-w.promptTop, w.Buf.Prompt()
	if row < 0 || row >= w.promptRows || p.Empty() {
		return
	}
	line, col := w.promptFirst+row, x-w.rect.X
	if a.ed.mode == modeInsert {
		at := p.PosAt(a.ed.promptRows(w, a.ed.textWidth(w)), line, col)
		p.Line, p.Off = at.Line, at.Off
	}
	a.drag = &mouseDrag{w: w, buf: w.Buf, prompt: true, line: line, col: col, x: x, y: y}
	a.selectClicked()
}

// opens says <CR> on the cursor's row does something: it opens, folds or
// sends it.
func (a *App) opens(w *Window) bool {
	l := a.ed.line(w)
	switch w.Buf.Kind {
	case buffers.KindSessions, buffers.KindGit, buffers.KindReview:
		return true
	case buffers.KindChat, buffers.KindPlugin:
		if l.Fold || l.Item != "" || l.Widget != nil && (l.Widget.Fold || l.Widget.Open != "") {
			return true
		}
	case buffers.KindTool:
		if buffers.IsMarkdown(l.Item) {
			return true
		}
	default:
		return false
	}
	_, _, ok := markdownAt(l, w.Col)
	return ok
}

// selectClicked selects the word of a double click, or the line of a triple
// one, as the start of a drag.
func (a *App) selectClicked() {
	d := a.drag
	if a.clicks < 2 {
		return
	}
	a.startDrag()
	w := d.w
	if a.clicks == 2 {
		a.ed.selectObject("i", 'w')
		return
	}
	rows := a.ed.rows(w)
	for w.vLine > 0 && rows.at(w.vLine).Wrapped {
		w.vLine--
	}
	for w.Cur+1 < rows.len() && rows.at(w.Cur+1).Wrapped {
		w.Cur++
	}
	w.vmode = 'V'
}

// startDrag starts the selection at the press.
func (a *App) startDrag() {
	d := a.drag
	a.normal()
	if d.prompt {
		a.ed.enterPrompt(d.w)
	}
	d.on = true
	a.selectTo(d.w, d.line, d.col)
	a.ed.visual('v')
}

// pickerMouse is the mouse in a picker: the wheel moves the selection, and a
// click on a row picks it, as <CR> does.
func (a *App) pickerMouse(btn tcell.ButtonMask, x, y int, pressed bool) {
	p := a.picker
	switch i := p.first + y - p.rows.Y; {
	case btn&tcell.WheelUp != 0:
		p.sel = max(p.sel-1, 0)
	case btn&tcell.WheelDown != 0:
		p.sel = max(min(p.sel+1, len(p.items)-1), 0)
	case pressed && p.rows.Contains(x, y) && i < len(p.items):
		p.sel = i
		a.finishPicker(true)
	}
}

// holds says the drag still has its window and mode: a key can end the
// selection, and an update can close the window, with the button down.
func (a *App) holds(d *mouseDrag) bool {
	return d != nil && a.ed.cur == d.w && d.w.Buf == d.buf && a.picker == nil &&
		(a.ed.mode == modeVisual) == d.on && a.ed.mode != modeCommand
}

// dragTo selects from the press to the pointer.
func (a *App) dragTo(x, y int) {
	d := a.drag
	if !a.holds(d) {
		a.drag = nil
		return
	}
	// The press can report again without a move; that keeps a clicked word.
	if x == d.x && y == d.y {
		return
	}
	if !d.on {
		a.startDrag()
	}
	d.x, d.y = x, y
	a.extend()
	a.timeDrag()
}

// extend brings the end of the selection to the pointer.
func (a *App) extend() {
	line, col := a.under(a.drag)
	a.selectTo(a.drag.w, line, col)
}

// past is -1 with the pointer above the text the drag began in, 1 below it,
// and 0 over it. The prompt scrolls by its own cursor.
func (d *mouseDrag) past() int {
	switch row := d.y - d.w.rect.Y - chromeRows; {
	case d.prompt:
	case row < 0:
		return -1
	case row >= d.w.textH:
		return 1
	}
	return 0
}

// evDragScroll scrolls for a drag held past the edge of its window: the
// terminal sends nothing while the pointer is still.
type evDragScroll struct {
	tcell.EventTime
	d *mouseDrag
}

func (a *App) timeDrag() {
	if d := a.drag; d.past() != 0 && !d.timed {
		d.timed = true
		a.after(dragScrollEvery, &evDragScroll{d: d})
	}
}

func (a *App) dragScroll(d *mouseDrag) {
	d.timed = false
	if a.drag != d || !a.holds(d) || d.past() == 0 {
		return
	}
	a.scroll(d.w, d.past())
	a.extend()
	a.timeDrag()
}

// selectTo puts the cursor on a row's text: the decoration before it is not
// copied, so it is not selected either.
func (a *App) selectTo(w *Window, line, col int) {
	a.ed.moveTo(w, line)
	w.Col = col
	a.ed.clampCol(w)
	w.Col = max(w.Col, a.ed.line(w).PrefixWidth())
	w.byMouse = true
}

// under is the row and column under the pointer. Above the text it is the
// start of the first row that shows, below it the end of the last one.
func (a *App) under(d *mouseDrag) (line, col int) {
	w := d.w
	if d.prompt {
		switch row := d.y - w.promptTop; {
		case row < 0:
			return max(w.promptFirst-1, 0), 0
		case row >= w.promptRows:
			return w.promptFirst + w.promptRows - 1, rowEnd
		default:
			return w.promptFirst + row, d.x - w.rect.X
		}
	}
	row := d.y - w.rect.Y - chromeRows
	if row < 0 {
		return w.Top, 0
	}
	at := min(row, w.textH-1)
	for at > 0 && w.lineAt(at) < 0 {
		at--
	}
	if at < row {
		return max(w.lineAt(at), 0), rowEnd
	}
	return max(w.lineAt(at), 0), d.x - w.rect.X - railWidth(w)
}

// drop ends a drag: the button went up, so what it selected is copied.
func (a *App) drop() {
	d := a.drag
	a.drag = nil
	if a.holds(d) && d.on {
		a.ed.yankVisual()
	}
}
