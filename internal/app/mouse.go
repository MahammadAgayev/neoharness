package app

import (
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
)

// doubleClick is the most time between two clicks on one cell that make a
// double click; the terminal sends only presses and releases.
const doubleClick = 400 * time.Millisecond

// wheelLines is how far one wheel step moves.
const wheelLines = 3

// dragScrollEvery is how often a selection held past the edge of its window
// takes one more row.
const dragScrollEvery = 50 * time.Millisecond

// rowEnd is a column past the end of any row; ClampCol brings it back.
const rowEnd = 1 << 20

// mouseState is the left button's state, as the terminal sends a press and a
// release. last is the last press, at x and y, and clicks how many came on one
// cell, for double and triple clicks.
type mouseState struct {
	down   bool
	drag   *mouseDrag
	last   time.Time
	x, y   int
	clicks int
}

// mouseDrag is the left button held down since a press on text.
type mouseDrag struct {
	w      *editor.Window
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
		was := a.button.down
		a.button.down = btn&tcell.Button1 != 0
		if was && a.button.down {
			a.dragTo(x, y)
			return
		}
		if was {
			a.drop()
			return
		}
		pressed = a.button.down
	}
	if a.picker != nil {
		a.pickerMouse(btn, x, y, pressed)
		return
	}
	if a.ed.Mode == editor.ModeCommand {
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
		a.ed.Keys.Op, a.ed.Keys.OpCount, a.ed.Keys.Count = 0, 0, 0
		a.click(w, x, y, ev.When())
	}
}

func (a *App) windowAt(x, y int) *editor.Window {
	for _, w := range a.ed.Root.Windows() {
		if w.Rect.Contains(x, y) {
			return w
		}
	}
	return nil
}

// normal leaves Insert or Visual in the window with focus, as <Esc> does.
// The first <Esc> can close only the completion menu.
func (a *App) normal() {
	for i := 0; i < 2 && a.ed.Mode != editor.ModeNormal; i++ {
		a.ed.Key(editor.KeyEvent("<Esc>"))
	}
}

// wheel scrolls a window. What you type or select stays: only Insert in a
// file ends, as its cursor cannot leave the view.
func (a *App) wheel(w *editor.Window, d int) {
	if w == a.ed.Cur && a.ed.Mode == editor.ModeInsert && w.Buf.Edit() != nil {
		a.normal()
	}
	a.scroll(w, d)
	if a.button.drag != nil && a.button.drag.on && a.holds(a.button.drag) {
		a.extend()
	}
}

// scroll moves the view of w by d rows, and its cursor only as far as it
// must to stay in the view.
func (a *App) scroll(w *editor.Window, d int) {
	n, h := w.DisplayLines(a.ed.TextWidth(w), a.th, a.ed.Spin).Len(), w.TextH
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
	if w.InPrompt {
		cur = &w.ChatCur
	}
	*cur = max(min(*cur, hi), lo)
	// A chat back at its end follows it again.
	w.Follow = w.Top == end && (w.Buf.Prompt() != nil || *cur == n-1)
	if !w.InPrompt {
		a.ed.ClampCol(w)
	}
}

func (a *App) click(w *editor.Window, x, y int, when time.Time) {
	if x != a.button.x || y != a.button.y || when.Sub(a.button.last) >= doubleClick || a.button.clicks == 3 {
		a.button.clicks = 0
	}
	a.button.clicks++
	a.button.last, a.button.x, a.button.y = when, x, y
	a.button.drag = nil
	a.normal()
	a.ed.Cur = w
	w.ByMouse = true
	r := w.Rect
	row := y - r.Y - editor.ChromeRows
	switch {
	case y == r.Y+r.H-1:
		// The status line only focuses.
	case row < w.TextH:
		li := w.LineAt(row)
		if li < 0 {
			return
		}
		a.ed.LeavePrompt(w)
		a.ed.MoveTo(w, li)
		w.Col = x - r.X - editor.RailWidth(w)
		a.ed.ClampCol(w)
		if a.button.clicks > 1 && a.opens(w) {
			if a.button.clicks == 2 {
				a.enter()
			}
			return
		}
		a.button.drag = &mouseDrag{w: w, buf: w.Buf, line: li, col: w.Col, x: x, y: y}
		a.selectClicked()
	case w.Buf.Prompt() != nil:
		a.clickPrompt(w, x, y)
	}
}

// clickPrompt starts Insert at the character under the pointer.
func (a *App) clickPrompt(w *editor.Window, x, y int) {
	a.ed.Insert('i')
	row, p := y-w.PromptTop, w.Buf.Prompt()
	if row < 0 || row >= w.PromptRows || p.Empty() {
		return
	}
	line, col := w.PromptFirst+row, x-w.Rect.X
	if a.ed.Mode == editor.ModeInsert {
		at := p.PosAt(a.ed.PromptRows(w, a.ed.TextWidth(w)), line, col)
		p.Line, p.Off = at.Line, at.Off
	}
	a.button.drag = &mouseDrag{w: w, buf: w.Buf, prompt: true, line: line, col: col, x: x, y: y}
	a.selectClicked()
}

// opens says <CR> on the cursor's row does something: it opens, folds or
// sends it.
func (a *App) opens(w *editor.Window) bool {
	l := a.ed.Line(w)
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
	d := a.button.drag
	if a.button.clicks < 2 {
		return
	}
	a.startDrag()
	w := d.w
	if a.button.clicks == 2 {
		a.ed.SelectObject("i", 'w')
		return
	}
	rows := a.ed.Rows(w)
	for w.VLine > 0 && rows.At(w.VLine).Wrapped {
		w.VLine--
	}
	for w.Cur+1 < rows.Len() && rows.At(w.Cur+1).Wrapped {
		w.Cur++
	}
	w.Vmode = 'V'
}

// startDrag starts the selection at the press.
func (a *App) startDrag() {
	d := a.button.drag
	a.normal()
	if d.prompt {
		a.ed.EnterPrompt(d.w)
	}
	d.on = true
	a.selectTo(d.w, d.line, d.col)
	a.ed.Visual('v')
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
	return d != nil && a.ed.Cur == d.w && d.w.Buf == d.buf && a.picker == nil &&
		(a.ed.Mode == editor.ModeVisual) == d.on && a.ed.Mode != editor.ModeCommand
}

// dragTo selects from the press to the pointer.
func (a *App) dragTo(x, y int) {
	d := a.button.drag
	if !a.holds(d) {
		a.button.drag = nil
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
	line, col := a.under(a.button.drag)
	a.selectTo(a.button.drag.w, line, col)
}

// past is -1 with the pointer above the text the drag began in, 1 below it,
// and 0 over it. The prompt scrolls by its own cursor.
func (d *mouseDrag) past() int {
	switch row := d.y - d.w.Rect.Y - editor.ChromeRows; {
	case d.prompt:
	case row < 0:
		return -1
	case row >= d.w.TextH:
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
	if d := a.button.drag; d.past() != 0 && !d.timed {
		d.timed = true
		a.sched.after(dragScrollEvery, &evDragScroll{d: d})
	}
}

func (a *App) dragScroll(d *mouseDrag) {
	d.timed = false
	if a.button.drag != d || !a.holds(d) || d.past() == 0 {
		return
	}
	a.scroll(d.w, d.past())
	a.extend()
	a.timeDrag()
}

// selectTo puts the cursor on a row's text: the decoration before it is not
// copied, so it is not selected either.
func (a *App) selectTo(w *editor.Window, line, col int) {
	a.ed.MoveTo(w, line)
	w.Col = col
	a.ed.ClampCol(w)
	w.Col = max(w.Col, a.ed.Line(w).PrefixWidth())
	w.ByMouse = true
}

// under is the row and column under the pointer. Above the text it is the
// start of the first row that shows, below it the end of the last one.
func (a *App) under(d *mouseDrag) (line, col int) {
	w := d.w
	if d.prompt {
		switch row := d.y - w.PromptTop; {
		case row < 0:
			return max(w.PromptFirst-1, 0), 0
		case row >= w.PromptRows:
			return w.PromptFirst + w.PromptRows - 1, rowEnd
		default:
			return w.PromptFirst + row, d.x - w.Rect.X
		}
	}
	row := d.y - w.Rect.Y - editor.ChromeRows
	if row < 0 {
		return w.Top, 0
	}
	at := min(row, w.TextH-1)
	for at > 0 && w.LineAt(at) < 0 {
		at--
	}
	if at < row {
		return max(w.LineAt(at), 0), rowEnd
	}
	return max(w.LineAt(at), 0), d.x - w.Rect.X - editor.RailWidth(w)
}

// drop ends a drag: the button went up, so what it selected is copied.
func (a *App) drop() {
	d := a.button.drag
	a.button.drag = nil
	if a.holds(d) && d.on {
		a.ed.YankVisual()
	}
}
