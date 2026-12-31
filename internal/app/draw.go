package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
	"github.com/MahammadAgayev/neoharness/internal/tui"
)

// scrollOff keeps this many lines visible around the cursor.
const scrollOff = 8

// margin keeps the windows off the terminal's edges: this many columns at
// the left and right.
const margin = 2

// The prompt grows to maxPromptLines before it scrolls.
const maxPromptLines = 12

func (a *App) draw() {
	s := a.s
	s.Clear()
	W, H := s.Size()
	if W < 20 || H < 6 {
		a.put(0, 0, W, "neoharness: window too small", a.th.Alert)
		s.Show()
		return
	}
	a.cursorX, a.cursorY = -1, -1
	if a.ed.Cur.Buf.Kind == buffers.KindChat {
		a.lastChat = a.ed.Cur
	}
	now := a.now()
	a.ed.Spin = phase(now, spinEvery)
	sep := func(x, y, h int) {
		for i := 0; i < h; i++ {
			s.SetContent(x, y+i, '│', nil, a.th.Separator)
		}
	}
	live := false
	// A blank row on top keeps the panes off the terminal's edge; the last
	// row is the command line.
	area := styled.Rect{X: margin, Y: 1, W: W - 2*margin, H: H - 2}
	a.ed.Root.Layout(area, sep)
	// Which sessions are on screen changes with every window command, so the
	// list is redrawn here rather than after each of them. Its rows fit the
	// width the layout gives.
	a.renderSessions()
	a.bindDiff()
	for _, w := range a.ed.Root.Windows() {
		a.drawWindow(w, w == a.ed.Cur)
		live = live || w.Buf.Live()
	}
	// The lead window may have scrolled while it was drawn.
	for _, w := range a.bindDiff() {
		a.drawWindow(w, false)
	}
	if a.picker != nil {
		a.drawPicker(W, H)
	}
	a.drawGlobal(W, H)
	a.setTitle()
	a.sendRexStatus()

	if a.cursorX >= 0 {
		s.ShowCursor(a.cursorX, a.cursorY)
	} else {
		s.HideCursor()
	}
	// The cursor is a block in Normal and Visual, and a line in Insert, as
	// in Vim.
	s.Bar = a.ed.Mode == editor.ModeInsert
	s.Show()
	a.sched.count++
	a.sched.last, a.sched.dirty = now, false
	a.scheduleNext(now, live)
}

// put draws text from x, clipped at maxX, and returns where it stopped.
func (a *App) put(x, y, maxX int, text string, st tcell.Style) int {
	return a.s.In(styled.Rect{X: x, Y: y, W: maxX - x, H: 1}).Text(x, y, text, st)
}

func (a *App) fill(x, y, maxX int, st tcell.Style) {
	for ; x < maxX; x++ {
		a.s.SetContent(x, y, ' ', nil, st)
	}
}

// promptGap is the padding below a chat's draft, above the status line.
const promptGap = 1

func (a *App) drawWindow(w *editor.Window, focused bool) {
	r := w.Rect
	if r.W < 4 || r.H < editor.ChromeRows+3 {
		return
	}
	a.renderPluginView(w, focused)
	a.loadHistory(w)
	a.drawStatus(w, r.Y+r.H-1, focused)
	g := a.layout(w, focused)
	lines, below := a.placeView(w, a.ed.TextWidth(w), g.h)
	if lines.Len() == 0 && w.Buf.Chat() != nil && w.Buf.Chat().Loading() {
		a.put(r.X, g.top, r.X+r.W, "reading history…", a.th.Fg3)
	}
	a.drawText(w, focused, lines, g, below)
	a.drawPrompt(w, focused, g)
	if w.Buf.Kind == buffers.KindChat {
		a.drawFloats(w, g.top, g.cardBottom)
	}
	if focused && a.menu != nil {
		a.drawMenu(w, g.top, g.promptTop)
	}
}

// loadHistory asks for the older part of a chat that a window shows, or of
// the chat a subagent's window belongs to.
func (a *App) loadHistory(w *editor.Window) {
	b := w.Buf
	if b.Kind == buffers.KindChat {
		if w.LinesBuf != b {
			b.Chat().RetryHistory()
		}
		a.fetchHistory(b)
	} else if b.Kind == buffers.KindTool && b.Workspace == a.srv.workspace && strings.HasPrefix(b.Name, subagentPrefix) {
		a.fetchHistory(a.chat(b.Session))
	}
}

// winRows is where the parts of a window go, as screen rows.
type winRows struct {
	top, h      int // the text: its first row and its height
	promptTop   int
	cardBottom  int
	prompt      []styled.Line
	promptCur   int // the row of the Normal cursor in prompt, or -1
	promptFirst int // the prompt row prompt[0] shows
}

// layout cuts a window into its text, the card above the prompt, and the
// prompt, the last rows of a chat window, under the stream.
func (a *App) layout(w *editor.Window, focused bool) winRows {
	b := w.Buf
	bottom := w.Rect.Y + w.Rect.H - 1
	g := winRows{top: w.Rect.Y + editor.ChromeRows, promptTop: bottom, promptCur: -1}
	if b.Prompt() != nil {
		g.prompt, g.promptCur, g.promptFirst = a.promptLines(w, focused)
		g.promptTop = bottom - promptGap - len(g.prompt)
	}
	textBottom := g.promptTop
	a.syncPromptDock(w, focused)
	// The transcript ends above the card, so the card hides none of it. A
	// blank row parts the card from the chat above and the prompt below.
	g.cardBottom = textBottom - 1
	if title, body, _ := a.card(w); title != "" && textBottom-len(body)-2 > g.top {
		textBottom -= len(body) + 2
	} else if b.Prompt() != nil {
		// A blank row parts the prompt from the chat or its dock.
		textBottom--
	}
	g.h = max(textBottom-g.top, 1)
	w.TextH = g.h
	return g
}

// placeView wraps the text to tw cells and puts the view of h rows where the
// cursor, Follow and a change of width say. It returns the rows, and whether
// lines came below the view while you read above.
func (a *App) placeView(w *editor.Window, tw, h int) (lines editor.ScreenRows, below bool) {
	b := w.Buf
	lines = w.DisplayLines(tw, a.th, a.ed.Spin)
	n := lines.Len()
	w.LinesN = n
	// With the cursor in the prompt, the transcript keeps its own place.
	cur := &w.Cur
	if w.InPrompt {
		cur = &w.ChatCur
	}
	// A selection in the transcript holds it still: new lines would move its
	// end and scroll the window under the person.
	follow := w.Follow && (w.Vmode == 0 || w.InPrompt)
	if w.LinesW > 0 && w.LinesW != tw && w.LinesBuf == b && !follow {
		// The rows wrapped again, so the same row number is other text.
		row := *cur - w.Top
		*cur = sameText(w.DisplayLines(w.LinesW, a.th, a.ed.Spin).All(), lines.All(), *cur)
		w.Top = *cur - row
		lines = w.DisplayLines(tw, a.th, a.ed.Spin)
	}
	w.LinesW, w.LinesBuf = tw, b
	if n == 0 {
		*cur = 0
	} else if follow || *cur >= n {
		*cur = n - 1
	}
	off := min(scrollOff, h/2)
	if w.ByMouse {
		off = 0
	}
	if *cur < w.Top+off {
		w.Top = max(*cur-off, 0)
	}
	if *cur >= w.Top+h-off {
		w.Top = *cur - h + off + 1
	}
	w.Top = max(min(w.Top, n-h), 0)
	if follow {
		w.Top = max(n-h, 0)
	}
	// What came while you read above says so in the row over the prompt.
	if w.Seen == nil {
		w.Seen = map[*buffers.Buffer]int{}
	}
	if c := b.Chat(); c != nil {
		if w.Top+h >= n {
			w.Seen[b] = c.Grew
		} else {
			below = c.Prompt != nil && c.Grew > w.Seen[b]
		}
	}
	// The dock stays above the prompt when the chat is short.
	w.DockFrom, w.DockGap = lines.DockFrom(), 0
	if rows := n - w.Top; rows < h && w.DockFrom < n {
		w.DockGap = h - rows
	}
	return lines, below
}

// drawText draws the rows of the view, the rail and the Normal cursor.
func (a *App) drawText(w *editor.Window, focused bool, lines editor.ScreenRows, g winRows, below bool) {
	r, b := w.Rect, w.Buf
	right, n, rail := r.X+r.W, lines.Len(), editor.RailWidth(w)
	editing := b.Edit() != nil && focused && a.ed.Mode == editor.ModeInsert
	showCursor := focused && !w.InPrompt && (a.ed.Mode == editor.ModeNormal || a.ed.Mode == editor.ModeVisual) || editing
	vl1, vl2 := -1, -1
	if w.Vmode != 0 && focused {
		vl1, vl2 = min(w.VLine, w.Cur), max(w.VLine, w.Cur)
	}
	c := a.s.In(styled.Rect{X: r.X, Y: g.top, W: r.W, H: g.h})
	for i := 0; i < g.h && w.Top+i < n; i++ {
		li := w.Top + i
		y := g.top + i
		if li >= w.DockFrom {
			y += w.DockGap
		}
		l := lines.At(li)
		var bg *tcell.Style
		if showCursor && li == w.Cur && w.Vmode == 0 || l.Tint {
			bg = &a.th.CursorLine
		}
		inSel := li >= vl1 && li <= vl2
		spans := l.Spans
		p := rowPaint{bg: bg, matches: a.matchCols(w, li, l), curCol: -1}
		if li == w.Cur {
			p.curCol = w.Col
		}
		if inSel {
			p.sel = func(col int) bool { return a.selected(w, li, col, l) }
		}
		x, cut := a.drawRow(c, r.X+rail, y, append(styled.CloneSpans(l.Prefix), spans...), p)
		if bg != nil {
			a.fill(x, y, right, a.th.CursorLine)
		} else if inSel && w.Vmode == 'V' {
			a.fill(x, y, right, a.th.Selection)
		}
		// A row that does not fit says so, as Neovim's listchars extends.
		if cut {
			st := a.th.Fg3
			if bg != nil {
				st = styled.Overlay(st, *bg)
			}
			a.put(right-1, y, right, "…", st)
		}
		if showCursor && li == w.Cur {
			a.cursorX, a.cursorY = r.X+rail+min(w.Col, r.W-rail-1), y
			// The caret of the prompt: you type here.
			if editing {
				a.put(r.X+rail, y, right, "›", styled.Overlay(a.th.Accent, a.th.CursorLine))
			}
		}
	}
	if showCursor && n == 0 && b.Prompt() == nil {
		a.cursorX, a.cursorY = r.X+rail, g.top
	}
	if rail > 0 {
		a.drawRail(w, lines.Text, g.top, g.h)
	}
	if below {
		// The blank row under the text, so it moves nothing.
		x := a.put(r.X+rail, g.top+g.h, right, "  ↓ ", a.th.Run)
		a.put(x, g.top+g.h, right, "more below", a.th.Fg3)
	}
}

// drawPrompt draws the prompt rows, each over its background.
func (a *App) drawPrompt(w *editor.Window, focused bool, g winRows) {
	if w.Buf.Prompt() == nil {
		return
	}
	w.PromptTop, w.PromptFirst, w.PromptRows = g.promptTop, g.promptFirst, len(g.prompt)
	r := w.Rect
	right := r.X + r.W
	promptBG := a.th.Base
	if focused && (a.ed.Mode == editor.ModeInsert || w.InPrompt) && !a.th.NoColor {
		promptBG = a.th.CursorLine
	}
	selecting := w.InPrompt && w.Vmode != 0 && focused
	for i, l := range g.prompt {
		y := g.promptTop + i
		bg := promptBG
		if i == g.promptCur {
			bg = a.th.StatusLine
		}
		a.fill(r.X, y, right, bg)
		for k := range l.Prefix {
			l.Prefix[k].Style = styled.Overlay(l.Prefix[k].Style, bg)
		}
		for k := range l.Spans {
			l.Spans[k].Style = styled.Overlay(l.Spans[k].Style, bg)
		}
		p := rowPaint{curCol: -1}
		if row := g.promptFirst + i; selecting && row >= min(w.VLine, w.Cur) && row <= max(w.VLine, w.Cur) {
			p.sel = func(col int) bool { return a.selected(w, row, col, l) }
		}
		a.drawRow(a.s.In(styled.Rect{X: r.X, Y: y, W: r.W, H: 1}), r.X, y, append(styled.CloneSpans(l.Prefix), l.Spans...), p)
	}
}

// rowPaint is how drawRow colors a row.
type rowPaint struct {
	bg      *tcell.Style       // under every cell, as the cursor line
	sel     func(col int) bool // the cells in the selection; nil for none
	matches [][2]int           // the cell ranges a search matches
	curCol  int                // where the match under the cursor starts, or -1
}

// drawRow draws spans from x, a grapheme at a time, until the tui.Viewport's
// right edge. It returns where it ended and whether the row did not fit.
func (a *App) drawRow(c tui.Viewport, x, y int, spans []styled.Span, p rowPaint) (int, bool) {
	right := c.Bounds.X + c.Bounds.W
	col, cut := 0, false
	for _, sp := range spans {
		g := uniseg.NewGraphemes(sp.Text)
		for g.Next() {
			gw := g.Width()
			if gw == 0 {
				continue
			}
			if x+gw > right {
				cut = true
				break
			}
			st := sp.Style
			if p.bg != nil {
				st = styled.Overlay(st, *p.bg)
			}
			if p.sel != nil && p.sel(col) {
				st = styled.Overlay(st, a.th.Selection)
			}
			for _, m := range p.matches {
				switch {
				case col < m[0] || col >= m[1]:
				case m[0] == p.curCol:
					st = a.th.CurSearch
				default:
					st = styled.Overlay(st, a.th.Search)
				}
			}
			c.Grapheme(x, y, gw, g.Runes(), st)
			x += gw
			col += gw
		}
	}
	return x, cut
}

// drawRail draws the outline of a document in its gutter: a dash per heading,
// longer for higher levels, the cursor's section heavier and brighter.
func (a *App) drawRail(w *editor.Window, lines []styled.Line, top, h int) {
	var heads []int
	cur := 0
	for i, l := range lines {
		if l.Head == 0 {
			continue
		}
		if i <= w.Cur {
			cur = len(heads)
		}
		heads = append(heads, i)
	}
	if len(heads) < 2 {
		return
	}
	rows := min(len(heads), h)
	first := max(min(cur-rows/2, len(heads)-rows), 0)
	y := top + (h-rows)/2
	for i := first; i < first+rows; i++ {
		dash, st := "─", a.th.Fg3
		if i == cur {
			dash, st = "━", a.th.Fg2
		}
		a.put(w.Rect.X+1, y+i-first, w.Rect.X+editor.RailWidth(w), strings.Repeat(dash, max(4-lines[heads[i]].Head, 1)), st)
	}
}

// drawMenu draws the completion popup just above the prompt.
func (a *App) drawMenu(w *editor.Window, top, bottom int) {
	m := a.menu
	r := w.Rect
	rows := min(len(m.items), menuRows, bottom-top-2)
	if rows < 1 {
		return
	}
	bw := 0
	for _, it := range m.items {
		bw = max(bw, styled.Width(it.glyph.Text+it.label))
		if it.note != "" {
			bw = max(bw, styled.Width(it.glyph.Text+it.label)+2+min(styled.Width(it.note), 40))
		}
	}
	bw = min(bw+4, r.W-4, 72)
	if bw < 12 {
		return
	}
	x0, y0 := r.X+2, bottom-rows-2
	th := a.th
	a.box(x0, y0, bw, rows+2, "", th.Accent)
	start := max(m.sel-rows+1, 0)
	for i := 0; i < rows && start+i < len(m.items); i++ {
		y := y0 + 1 + i
		it := m.items[start+i]
		glyphSt, st := it.glyph.Style, th.Fg2
		if start+i == m.sel {
			a.fill(x0+1, y, x0+bw-1, th.CursorLine)
			glyphSt, st = styled.Overlay(glyphSt, th.CursorLine), styled.Overlay(th.Fg.Bold(true), th.CursorLine)
		}
		x := a.put(x0+2, y, x0+bw-2, it.glyph.Text, glyphSt)
		x = a.put(x, y, x0+bw-2, styled.Truncate(it.label, x0+bw-2-x), st)
		if it.note != "" && x+3 < x0+bw-2 {
			note := th.Fg3
			if start+i == m.sel {
				note = styled.Overlay(note, th.CursorLine)
			}
			a.put(x+2, y, x0+bw-2, styled.Truncate(it.note, x0+bw-2-x-2), note)
		}
	}
}

func (a *App) selected(w *editor.Window, li, col int, l styled.Line) bool {
	if w.Vmode == 'V' {
		return true
	}
	if w.Vmode == editor.VBlock {
		return col >= min(w.VCol, w.Col) && col <= max(w.VCol, w.Col)
	}
	l1, c1, l2, c2 := w.VLine, w.VCol, w.Cur, w.Col
	if l2 < l1 || l2 == l1 && c2 < c1 {
		l1, c1, l2, c2 = l2, c2, l1, c1
	}
	if li == l1 && col < c1 {
		return false
	}
	if li == l2 && col > c2 {
		return false
	}
	return true
}

// matchCols is where the search being typed matches row li of w, as
// columns from the start of the row, its prefix included.
func (a *App) matchCols(w *editor.Window, li int, l styled.Line) [][2]int {
	if a.ed.Mode != editor.ModeCommand || a.inc == nil || a.inc.w != w || a.inc.re == nil {
		return nil
	}
	text, pw := l.Text(), l.PrefixWidth()
	var cols [][2]int
	for _, m := range a.inc.re.FindAllStringIndex(text, -1) {
		if m[1] > m[0] {
			cols = append(cols, [2]int{pw + styled.Width(text[:m[0]]), pw + styled.Width(text[:m[1]])})
		}
	}
	return cols
}

// sameText is the row of lines that shows the text row i of old showed:
// the same block, as far into it.
func sameText(old, lines []styled.Line, i int) int {
	if i < 0 || i >= len(old) {
		return i
	}
	blk := old[i].Block
	from, to := i, i
	for from > 0 && old[from-1].Block == blk {
		from--
	}
	for to+1 < len(old) && old[to+1].Block == blk {
		to++
	}
	first := slices.IndexFunc(lines, func(l styled.Line) bool { return l.Block == blk })
	if first < 0 {
		return i
	}
	last := first
	for last+1 < len(lines) && lines[last+1].Block == blk {
		last++
	}
	return first + (i-from)*(last-first+1)/(to-from+1)
}

// promptLines renders the prompt and places the cursor in it. It returns
// the row of the Normal cursor, -1 when there is none, and the prompt row
// the first line shows, as long prompts scroll.
func (a *App) promptLines(w *editor.Window, focused bool) ([]styled.Line, int, int) {
	p := w.Buf.Prompt()
	writing := focused && a.ed.Mode == editor.ModeInsert
	bottom := w.Rect.Y + w.Rect.H - 1 - promptGap
	a.ed.FitPrompt(w)
	rows := a.ed.PromptRows(w, a.ed.TextWidth(w))
	if p.Empty() {
		// An empty prompt says who you write to.
		rows[0].Spans = []styled.Span{{Text: "write to " + w.Buf.Session, Style: a.th.Fg3}}
	}
	// The cursor's row: where you type, or the Normal cursor in the prompt.
	row, col := -1, 0
	switch {
	case writing:
		row, col = p.RowCol(rows, p.Cursor())
	case focused && w.InPrompt && (a.ed.Mode == editor.ModeNormal || a.ed.Mode == editor.ModeVisual):
		row, col = min(w.Cur, len(rows)-1), w.Col
	}
	limit := min(maxPromptLines, max(w.Rect.H-editor.ChromeRows-4, 1))
	hidden := max(len(rows)-limit, 0)
	if row >= 0 && row < hidden {
		hidden = row
	}
	lines := rows[hidden:min(hidden+limit, len(rows))]
	mark := a.th.Fg3
	if writing {
		mark = a.th.Accent
	}
	lines[0].Prefix = []styled.Span{{Text: a.th.Marker(), Style: mark}}
	if row < 0 {
		return lines, -1, hidden
	}
	a.cursorX = w.Rect.X + min(col, w.Rect.W-1)
	a.cursorY = bottom - len(lines) + row - hidden
	if a.ed.Mode != editor.ModeNormal {
		return lines, -1, hidden
	}
	return lines, row - hidden, hidden
}

// drawStatus draws a pane's status line, its last row, as a bar: its name
// and state on the left, the chat's queue, branch, model and context on the
// right. The pane with focus has a brighter bar, its name in bold and its
// meta in color, as Vim's StatusLine; the others are quieter, StatusLineNC.
func (a *App) drawStatus(w *editor.Window, y int, focused bool) {
	r := w.Rect
	right := r.X + r.W
	b := w.Buf
	th := a.th
	bar := th.StatusLineNC
	if focused {
		bar = th.StatusLine
	}
	a.fill(r.X, y, right, bar)
	put := func(x int, text string, st tcell.Style) int { return a.put(x, y, right, text, styled.Overlay(st, bar)) }
	v := a.srv.sessions[b.Session]
	if b.Kind == buffers.KindChat && a.pluginStatusLine(styled.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1}, v, focused, bar) {
		return
	}
	dim := th.Fg3
	// color is a meta part's own color in the pane with focus.
	color := func(st tcell.Style) tcell.Style {
		if focused {
			return st
		}
		return dim
	}
	x := r.X + 1
	// The workspace shows only for a pane of another one; the command line
	// names this one.
	if b.Workspace != "" && b.Workspace != a.srv.workspace {
		x = put(x, a.srv.label(b.Workspace)+" · ", th.Run)
	}
	name, nameSt := bufTitle(b), th.Fg2
	if e := b.Edit(); e != nil && e.Dirty {
		name += " [+]"
	}
	if focused {
		nameSt = th.Fg.Bold(true)
	}
	x = put(x, name, nameSt) + 2
	if b.Kind != buffers.KindChat {
		return
	}
	glyphSt := th.State(v.State)
	// What needs the person keeps its color in every pane.
	if !focused && v.State != protocol.StateWaiting && v.State != protocol.StateFailed {
		glyphSt = dim
	}
	x = put(x, a.glyph(v.State)+" ", glyphSt)
	put(x, styled.ViewLabel(v), color(th.Fg2))
}

func bufTitle(b *buffers.Buffer) string {
	switch b.Kind {
	case buffers.KindChat:
		return b.Session
	case buffers.KindSessions:
		return "sessions"
	case buffers.KindMessages:
		return "messages"
	case buffers.KindHelp:
		return "help"
	case buffers.KindFile:
		return b.Edit().Name
	case buffers.KindPlugin, buffers.KindTool:
		return b.Title
	case buffers.KindReview:
		return "diff"
	case buffers.KindGit:
		return "stage"
	}
	return b.Name
}

// drawFloats draws the permission and paused cards over a chat window.
// card is the box a waiting chat shows above its prompt: its title and
// rows, and its width. No title, no card.
func (a *App) card(w *editor.Window) (title string, body [][]styled.Span, bw int) {
	v, ok := a.srv.sessions[w.Buf.Session]
	if w.Buf.Kind != buffers.KindChat || !ok {
		return
	}
	bw = a.ed.TextWidth(w)
	if bw < 20 {
		return
	}
	if v.State != protocol.StateWaiting {
		return
	}
	th := a.th
	switch {
	case v.Permission != nil:
		title = "permission"
		body = [][]styled.Span{{{Text: v.Permission.Tool, Style: th.Fg2}}}
		if from := v.Permission.From; from != "" {
			body[0] = append(body[0], styled.Span{Text: " · from " + styled.Truncate(from, bw-styled.Width(v.Permission.Tool)-10), Style: th.Fg3})
		}
		var rows [][]styled.Span
		for _, l := range strings.Split(v.Permission.Detail, "\n") {
			for _, r := range styled.Wrap([]styled.Span{{Text: l, Style: th.Fg}}, bw-2, nil, nil) {
				rows = append(rows, r.Spans)
			}
		}
		if len(rows) > commandRows {
			rows = rows[:commandRows]
			rows[commandRows-1] = append(styled.CloneSpans(rows[commandRows-1]), styled.Span{Text: " …", Style: th.Fg3})
		}
		body = append(body, rows...)
		// What "always" would allow is part of the decision, not a key hint.
		hint := "<Space>a allow · x deny"
		if sc := v.Permission.Scope; sc != "" {
			body = append(body, []styled.Span{{Text: "always: " + styled.Truncate(sc, bw-10), Style: th.Fg3}})
			hint = "<Space>a allow · A always · x deny"
		}
		body = append(body, []styled.Span{{Text: styled.Truncate(hint, bw-2), Style: th.Fg3}})
	case v.Waiting == "paused":
		title = "paused"
		body = [][]styled.Span{{{Text: "paused", Style: th.Fg2}}, {{Text: "write to continue", Style: th.Fg3}}}
	}
	return title, body, bw
}

// commandRows is the most rows of a command the card shows.
const commandRows = 8

// drawFloats draws the card in the rows the transcript left for it, just
// above bottom.
func (a *App) drawFloats(w *editor.Window, top, bottom int) {
	title, body, bw := a.card(w)
	if title == "" {
		return
	}
	// One blank row parts the card from the chat above it.
	y0 := bottom - len(body)
	if y0-1 <= top {
		return
	}
	x0 := w.Rect.X
	for i, spans := range body {
		a.fill(x0, y0+i, x0+bw, a.th.Base)
		x := a.put(x0, y0+i, x0+bw, "┃ ", a.th.Wait)
		for _, sp := range spans {
			x = a.put(x, y0+i, x0+bw, sp.Text, sp.Style)
		}
	}
}

// box draws a rounded border and clears its inside to the terminal's own
// background, so floats stay transparent.
func (a *App) box(x, y, w, h int, title string, st tcell.Style) {
	wScreen, hScreen := a.s.Size()
	a.s.In(styled.Rect{W: wScreen, H: hScreen}).Box(styled.Rect{X: x, Y: y, W: w, H: h}, title, st, a.th.Base)
}

func (a *App) drawPicker(W, H int) {
	p := a.picker
	bw := min(W-8, 84)
	labelW, details := 0, false
	for _, it := range p.items {
		labelW = max(labelW, styled.Width(it.label))
		details = details || it.detail != ""
	}
	// Without details, as in an outline, the label has the whole row.
	switch {
	case details:
		labelW = min(labelW, bw/3)
	default:
		labelW = min(labelW, bw-6)
	}
	maxH := 22
	bh := min(H-6, maxH)
	if p.all > 0 {
		bh = min(bh, p.all+4)
	}
	x0, y0 := (W-bw)/2, (H-bh)/3
	area := styled.Rect{X: x0, Y: y0, W: bw, H: bh}
	node := renderNode{bounds: area, paint: func(c tui.Viewport) { paintPicker(c, area, p, a.th, labelW) }}
	node.draw(a.s.In(styled.Rect{W: W, H: H}))
	a.cursorX, a.cursorY = min(x0+4+styled.Width(string(p.Text[:p.Cur])), x0+bw-2), y0+1
}

func paintPicker(c tui.Viewport, area styled.Rect, p *picker, th *styled.Theme, labelW int) {
	x0, y0, bw, bh := area.X, area.Y, area.W, area.H
	c.Box(area, p.title, th.Accent, th.Base)
	inner := x0 + bw - 2
	body := c.Clip(styled.Rect{X: x0 + 1, Y: y0 + 1, W: bw - 3, H: bh - 2})
	qx := body.Text(x0+2, y0+1, "› ", th.Accent)
	body.Text(qx, y0+1, string(p.Text), th.Fg)
	count := fmt.Sprintf("%d", len(p.items))
	body.Text(inner-styled.Width(count), y0+1, count, th.Fg3)
	c.Fill(styled.Rect{X: x0 + 1, Y: y0 + 2, W: bw - 2, H: 1}, '─', th.Separator)
	rows := bh - 4
	start := max(p.sel-rows+1, 0)
	y := y0 + 3
	p.rows, p.first = styled.Rect{X: x0 + 1, Y: y, W: bw - 2, H: rows}, start
	for i := start; i < len(p.items) && y < y0+3+rows; i++ {
		it := p.items[i]
		selected := i == p.sel
		sel := func(st tcell.Style) tcell.Style {
			if selected {
				return styled.Overlay(st, th.CursorLine)
			}
			return st
		}
		if selected {
			c.Fill(styled.Rect{X: x0 + 1, Y: y, W: bw - 2, H: 1}, ' ', th.CursorLine)
		}
		glyphSt, labelSt := it.glyph.Style, th.Fg2
		if selected {
			labelSt = th.Fg.Bold(true)
		}
		if it.done {
			glyphSt, labelSt = th.Fg3, th.Fg3
		}
		x := body.Text(x0+2, y, it.glyph.Text+" ", sel(glyphSt))
		dx := body.Text(x, y, pad(styled.Truncate(it.label, labelW), labelW+2), sel(labelSt))
		body.Text(dx, y, styled.Truncate(styled.Flatten(it.detail), inner-dx), sel(th.Fg3))
		y++
	}
	if len(p.items) == 0 {
		body.Text(x0+2, y0+3, "no matches", th.Fg3)
	}
}

func (a *App) drawGlobal(W, H int) {
	y := H - 1
	th := a.th
	if a.ed.Mode == editor.ModeCommand {
		x := a.put(0, y, W, string(a.cmd.prefix), th.Accent)
		a.put(x, y, W, string(a.cmd.Text), th.Fg)
		a.cursorX, a.cursorY = x+styled.Width(string(a.cmd.Text[:a.cmd.Cur])), y
		if c := a.cmd; c.comp != nil {
			hint := strings.Join(c.comp, "  ")
			a.put(max(W-styled.Width(hint)-1, x+len(c.Text)+4), y, W, styled.Truncate(hint, W/2), th.Fg3)
		}
		return
	}
	// Right side: keys typed so far, as Vim's showcmd, then the project and
	// what waits and runs in it.
	var right []styled.Span
	if a.ed.Keys.RecordInto != 0 {
		right = append(right, styled.Span{Text: "recording @" + string(a.ed.Keys.RecordInto) + "  ", Style: th.Fg3})
	}
	show := a.ed.Keys.Typed()
	if a.ed.Keys.Waiting != nil {
		show = a.ed.Keys.WaitKeys
	}
	if show != "" {
		right = append(right, styled.Span{Text: show + "  ", Style: th.Fg3})
	}
	if a.srv.workspace != "" {
		right = append(right, styled.Span{Text: a.srv.label(a.srv.workspace), Style: th.Fg2})
	}
	running := 0
	for _, v := range a.srv.sessions {
		if v.State == protocol.StateRunning {
			running++
		}
	}
	if n := len(a.srv.waits); n > 0 {
		right = append(right, styled.Span{Text: fmt.Sprintf("  ◆ %d waiting", n), Style: th.Wait})
	}
	if running > 0 {
		right = append(right, styled.Span{Text: fmt.Sprintf("  ● %d running", running), Style: th.Run})
	}
	rx := W - margin
	for _, sp := range right {
		rx -= styled.Width(sp.Text)
	}
	for x, i := rx, 0; i < len(right); i++ {
		x = a.put(x, y, W, right[i].Text, right[i].Style)
	}

	x := margin + 1
	if a.srv.offline {
		x = a.put(x, y, W, "● offline  ", th.Alert)
	}
	// Other modes show themselves: the colored caret in Insert, the
	// command line, the picker box. Visual needs a word to tell v, V and <C-v> apart.
	if a.ed.Mode == editor.ModeVisual {
		label := "visual"
		switch a.ed.Cur.Vmode {
		case 'V':
			label = "v-line"
		case editor.VBlock:
			label = "v-block"
		}
		x = a.put(x, y, W, label, th.Fg3) + 2
	}
	a.put(x, y, rx-1, styled.Truncate(a.notice, rx-x-2), a.noticeSt)
}

// setTitle names the project in the terminal's tab, and marks it while
// something in it waits for the person, so another tab shows it too.
func (a *App) setTitle() {
	t := a.srv.label(a.srv.workspace)
	if len(a.srv.waits) > 0 {
		t = "◆ " + t
	}
	if t != a.title {
		a.title = t
		a.s.SetTitle(t)
	}
}

// ago is a board row's time: one unit, at most three columns, so the
// column stays even.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// agoTurns is when ago(now-since) next changes.
func agoTurns(since, now time.Time) time.Time {
	d, unit := now.Sub(since), time.Minute
	switch {
	case d >= 24*time.Hour:
		unit = 24 * time.Hour
	case d >= time.Hour:
		unit = time.Hour
	}
	return since.Add((d/unit + 1) * unit)
}

func shortHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func (a *App) syncPromptDock(w *editor.Window, focused bool) {
	if w.Buf.Kind != buffers.KindChat {
		return
	}
	w.Dock = nil
	rows := a.dockRows(w, focused)
	if len(rows) == 0 {
		return
	}
	w.Dock = append(make([]styled.Line, 1, len(rows)+1), rows...)
	for i := range w.Dock {
		w.Dock[i].Block = w.Buf.Chat().Blocks()
	}
}
