package app

import (
	"sort"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// pickItem is one row of a picker.
type pickItem struct {
	glyph  styled.Span
	label  string
	detail string
	value  string // a Lua picker's result ID, or text inserted by completion
	// note is a muted line after the label in the completion popup; it is
	// not matched.
	note string
	run  func()
	// split opens the row in a split, right of the window (vert) or above
	// it: <C-v> and <C-x>, as in Telescope.
	split func(vert bool)
	// session is set on a row that is a session, so <C-d> can delete it.
	session string
	// wait is set on a row of the waits list, so <C-d> can dismiss it, and
	// done on one that left the list while the picker is open.
	wait string
	done bool
	row  int // the transcript row of a search result
}

// picker is a floating fuzzy finder.
type picker struct {
	editor.LineInput
	title  string
	sel    int
	items  []pickItem
	source func(q string) []pickItem
	// all is how many rows the picker has before a query; its box fits them.
	all int
	// waits says the picker is the waits list, which follows the server.
	waits  bool
	grep   bool
	plugin *pluginPrompt
	// rows is where the rows were last drawn, and first the item on top.
	rows  styled.Rect
	first int
}

func (a *App) openPicker(title string, source func(q string) []pickItem) {
	if a.picker != nil && a.picker.plugin != nil {
		a.closePicker()
	}
	a.picker = &picker{title: title, source: source}
	a.picker.items = source("")
	a.picker.all = len(a.picker.items)
	a.ed.Mode = editor.ModePicker
}

// fuzzy filters items whose label contains the query's letters in order,
// best matches first: contiguous runs and an early start score higher.
func fuzzy(items []pickItem, q string) []pickItem {
	if q == "" {
		return items
	}
	type scored struct {
		it    pickItem
		score int
	}
	var out []scored
	ql := []rune(strings.ToLower(q))
	for _, it := range items {
		s, ok := fuzzyScore([]rune(strings.ToLower(it.label+" "+it.detail)), ql)
		if ok {
			out = append(out, scored{it, s})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	res := make([]pickItem, len(out))
	for i, s := range out {
		res[i] = s.it
	}
	return res
}

func fuzzyScore(text, q []rune) (int, bool) {
	score, qi, run := 0, 0, 0
	for i, r := range text {
		if qi == len(q) {
			break
		}
		if r == q[qi] {
			run++
			score += 1 + run*2
			if i == 0 || !unicode.IsLetter(text[i-1]) {
				score += 3
			}
			qi++
		} else {
			run = 0
		}
	}
	return score - len(text)/10, qi == len(q)
}

func (a *App) pickerKey(k string, ev *tcell.EventKey) {
	p := a.picker
	switch k {
	case "<Esc>", "<C-c>":
		a.closePicker()
	case "<CR>":
		a.finishPicker(true)
	case "<C-d>":
		if p.sel >= len(p.items) {
			break
		}
		switch it := p.items[p.sel]; {
		case it.wait != "" && !it.done:
			a.dismissWait(it.wait)
		case it.session != "":
			a.closePicker()
			a.askDelete(it.session)
		}
	case "<C-v>", "<C-x>":
		if p.sel < len(p.items) && p.items[p.sel].split != nil {
			split := p.items[p.sel].split
			a.closePicker()
			split(k == "<C-v>")
		}
	case "<Down>", "<C-n>", "<C-j>", "<Tab>":
		if len(p.items) > 0 {
			p.sel = (p.sel + 1) % len(p.items)
		}
	case "<Up>", "<C-p>", "<C-k>", "<S-Tab>":
		if len(p.items) > 0 {
			p.sel = (p.sel - 1 + len(p.items)) % len(p.items)
		}
	default:
		before := string(p.Text)
		p.Key(k, ev.Rune(), ev.Key() == tcell.KeyRune)
		if string(p.Text) != before {
			p.refresh()
		}
	}
}

func (p *picker) refresh() {
	p.items = p.source(string(p.Text))
	p.sel = 0
}

func (p *picker) refreshGrep() {
	var selected pickItem
	if p.sel < len(p.items) {
		selected = p.items[p.sel]
	}
	p.refresh()
	for i, item := range p.items {
		if item.label == selected.label && item.row == selected.row {
			p.sel = i
			break
		}
	}
}

func (a *App) closePicker() { a.finishPicker(false) }

func (a *App) finishPicker(accept bool) {
	p := a.picker
	a.picker, a.ed.Mode, a.sched.dirty = nil, editor.ModeNormal, true
	switch {
	case p == nil:
	case p.plugin != nil:
		p.answerPlugin(accept)
	case accept && p.sel < len(p.items):
		if run := p.items[p.sel].run; run != nil {
			run()
		}
	}
}

func (a *App) sessionItems() []pickItem {
	var items []pickItem
	for _, n := range a.srv.listOrder() {
		v, ok := a.srv.sessions[n]
		// A resolved session only fills the list; :reopen brings it back.
		if !ok || v.State == protocol.StateResolved {
			continue
		}
		it := a.sessionItem(v)
		it.label = n
		items = append(items, it)
	}
	return items
}

// goSession shows a session of the project.
func (a *App) goSession(workspace, session string) {
	if workspace == a.srv.workspace {
		a.showSession(session)
	}
}

func (a *App) sessionItem(v protocol.SessionView) pickItem {
	name := v.Name
	return pickItem{
		glyph:   styled.Span{Text: styled.StateGlyph(v.State), Style: a.th.State(v.State)},
		detail:  a.sessionDetail(v),
		run:     func() { a.showSession(name) },
		split:   func(vert bool) { a.splitSession(name, vert) },
		session: name,
	}
}

func (a *App) sessionDetail(v protocol.SessionView) string {
	detail := styled.ViewLabel(v)
	switch {
	case v.Permission != nil:
		detail += " · permission · " + v.Permission.Tool
	case v.Waiting == "paused":
		detail += " · paused"
	case v.State == protocol.StateWaiting:
		detail += " · question"
	}
	if (v.State == protocol.StateRunning || v.State == protocol.StateWaiting) && !v.Since.IsZero() {
		detail += " · " + buffers.Elapsed(a.now().Sub(v.Since))
	}
	if w := wakeLabel(v); w != "" {
		detail += " · " + w
	}
	return detail
}

// pickSessions picks an open session of the project.
func (a *App) pickSessions() {
	if a.srv.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	items := a.sessionItems()
	a.openPicker("sessions", func(q string) []pickItem { return fuzzy(items, q) })
}

func (a *App) pickBuffers() {
	var items []pickItem
	if a.srv.workspace != "" {
		items = a.sessionItems()
		if a.sessionsBuf != nil {
			b := a.sessionsBuf
			items = append(items, pickItem{glyph: styled.Span{Text: "≡", Style: a.th.Fg3}, label: "sessions", detail: b.Name, run: func() { a.ed.ShowBuf(a.ed.Cur, b) },
				split: func(vert bool) { a.ed.SplitCur(vert, b) }})
		}
	}
	for _, b := range []*buffers.Buffer{a.messagesBuf, a.helpBuf()} {
		b := b
		label := strings.TrimPrefix(b.Name, "neoharness://")
		items = append(items, pickItem{glyph: styled.Span{Text: "≡", Style: a.th.Fg3}, label: label, detail: b.Name, run: func() { a.ed.ShowBuf(a.ed.Cur, b) },
			split: func(vert bool) { a.ed.SplitCur(vert, b) }})
	}
	a.openPicker("buffers", func(q string) []pickItem { return fuzzy(items, q) })
}

// pickGrep searches every transcript in the workspace as the query is typed.
func (a *App) pickGrep() {
	if a.srv.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	a.openPicker("search transcripts", func(q string) []pickItem {
		if strings.TrimSpace(q) == "" {
			return nil
		}
		fold := strings.ToLower(q) == q
		var items []pickItem
		reading := false
		for _, n := range a.srv.listOrder() {
			b := a.chat(n)
			if !reading {
				a.fetchHistory(b)
				reading = b.Chat().Loading()
			}
			if !b.Chat().Loaded() {
				continue
			}
			w := 80
			if last := b.Chat().Width(); last > 0 {
				w = last
			}
			for i, l := range b.Lines(w, a.th, a.ed.Spin) {
				text := l.Text()
				hay := text
				if fold {
					hay = strings.ToLower(text)
				}
				at := strings.Index(hay, q)
				if at < 0 {
					continue
				}
				// The row starts a little before the match, so the match
				// shows even late in a long line.
				detail := strings.TrimSpace(text)
				if at > 24 && len(hay) == len(text) {
					cut := strings.LastIndex(text[:at-12], " ")
					detail = "…" + strings.TrimSpace(text[max(cut, 0):])
				}
				name, line := n, i
				v := a.srv.sessions[n]
				items = append(items, pickItem{
					glyph:  styled.Span{Text: styled.StateGlyph(v.State), Style: a.th.State(v.State)},
					label:  n,
					detail: detail,
					row:    line,
					run: func() {
						a.showSession(name)
						a.ed.MoveTo(a.ed.Cur, line)
						a.ed.Cur.Follow = false
					},
					split: func(vert bool) {
						a.splitSession(name, vert)
						a.ed.MoveTo(a.ed.Cur, line)
						a.ed.Cur.Follow = false
					},
				})
				if len(items) >= 200 {
					return items
				}
			}
		}
		return items
	})
	a.picker.grep = true
}
