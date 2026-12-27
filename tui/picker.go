package tui

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/api/model"
)

// pickItem is one row of a picker.
type pickItem struct {
	glyph  Span
	label  string
	detail string
	value  string // the ID returned by a Lua picker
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
	lineInput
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
	id     widgetID
}

func (a *App) openPicker(title string, source func(q string) []pickItem) {
	if a.picker != nil && a.picker.plugin != nil {
		a.closePicker()
	}
	a.picker = &picker{title: title, source: source, id: widgetID{generation: a.nextWidgetGeneration()}}
	a.picker.items = source("")
	a.picker.all = len(a.picker.items)
	a.mode = modePicker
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
		a.dispatchWidgetAction(widgetActionID{p.id, widgetAccept})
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
		before := string(p.text)
		p.key(k, ev.Rune(), ev.Key() == tcell.KeyRune)
		if string(p.text) != before {
			p.refresh()
		}
	}
}

func (p *picker) refresh() {
	p.items = p.source(string(p.text))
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

func (a *App) closePicker() {
	if a.picker != nil {
		a.dispatchWidgetAction(widgetActionID{a.picker.id, widgetCancel})
		return
	}
	a.mode = modeNormal
}

func (a *App) finishPicker(action widgetActionID) bool {
	p := a.picker
	if p == nil || p.id != action.owner {
		return false
	}
	a.picker, a.mode, a.dirty = nil, modeNormal, true
	if p.plugin != nil {
		p.completePluginPrompt(action.action == widgetAccept)
	} else if action.action == widgetAccept && p.sel < len(p.items) {
		if run := p.items[p.sel].run; run != nil {
			run()
		}
	}
	return true
}

func (a *App) sessionItems() []pickItem {
	var items []pickItem
	for _, n := range a.allSessions() {
		v, ok := a.sessions[n]
		// A resolved session only fills the list; :reopen brings it back.
		if !ok || v.State == model.StateResolved {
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
	if workspace == a.workspace {
		a.showSession(session)
	}
}

func (a *App) sessionItem(v model.SessionView) pickItem {
	name := v.Name
	return pickItem{
		glyph:   Span{stateGlyph(v.State), a.th.state(v.State)},
		detail:  a.sessionDetail(v),
		run:     func() { a.showSession(name) },
		split:   func(vert bool) { a.splitSession(name, vert) },
		session: name,
	}
}

func (a *App) sessionDetail(v model.SessionView) string {
	detail := viewLabel(v)
	switch {
	case v.Permission != nil:
		detail += " · permission · " + v.Permission.Tool
	case v.Waiting == "paused":
		detail += " · paused"
	case v.State == model.StateWaiting:
		detail += " · question"
	}
	if (v.State == model.StateRunning || v.State == model.StateWaiting) && !v.Since.IsZero() {
		detail += " · " + elapsed(a.now().Sub(v.Since))
	}
	if w := wakeLabel(v); w != "" {
		detail += " · " + w
	}
	return detail
}

func (a *App) artifactItems() []pickItem {
	var items []pickItem
	for _, art := range a.artifacts {
		art := art
		items = append(items, pickItem{
			glyph:  Span{"◇", a.th.Run},
			label:  art.Name,
			detail: fmt.Sprintf("%s · %s · v%d", art.Title, art.Session, art.Version),
			run:    func() { a.openArtifact(art.Name) },
			split: func(vert bool) {
				a.splitCur(vert, nil)
				a.openArtifact(art.Name)
			},
		})
	}
	return items
}

func (a *App) pickArtifacts() {
	if a.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	if len(a.artifacts) == 0 {
		a.notify("no artifacts yet", a.th.Fg3)
		return
	}
	items := a.artifactItems()
	a.openPicker("artifacts", func(q string) []pickItem { return fuzzy(items, q) })
}

// pickSessions picks an open session of the project.
func (a *App) pickSessions() {
	if a.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	items := a.sessionItems()
	a.openPicker("sessions", func(q string) []pickItem { return fuzzy(items, q) })
}

func (a *App) pickBuffers() {
	var items []pickItem
	if a.workspace != "" {
		items = append(a.sessionItems(), a.artifactItems()...)
		if a.sessionsBuf != nil {
			b := a.sessionsBuf
			items = append(items, pickItem{glyph: Span{"≡", a.th.Fg3}, label: "sessions", detail: b.Name, run: func() { a.showBuf(a.cur, b) },
				split: func(vert bool) { a.splitCur(vert, b) }})
		}
	}
	for _, b := range []*Buffer{a.messagesBuf, a.helpBuf()} {
		b := b
		label := strings.TrimPrefix(b.Name, "neoharness://")
		items = append(items, pickItem{glyph: Span{"≡", a.th.Fg3}, label: label, detail: b.Name, run: func() { a.showBuf(a.cur, b) },
			split: func(vert bool) { a.splitCur(vert, b) }})
	}
	a.openPicker("buffers", func(q string) []pickItem { return fuzzy(items, q) })
}

// pickGrep searches every transcript in the workspace as the query is typed.
func (a *App) pickGrep() {
	if a.workspace == "" {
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
		for _, n := range a.allSessions() {
			b := a.chat(n)
			if !reading {
				a.fetchHistory(b)
				reading = b.history.request != nil
			}
			if !b.history.loaded {
				continue
			}
			w := 80
			if b.linesW > 0 {
				w = b.linesW
			}
			for i, l := range b.Lines(w, a.th, a.spin) {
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
				v := a.sessions[n]
				items = append(items, pickItem{
					glyph:  Span{stateGlyph(v.State), a.th.state(v.State)},
					label:  n,
					detail: detail,
					row:    line,
					run: func() {
						a.showSession(name)
						a.moveTo(a.cur, line)
						a.cur.Follow = false
					},
					split: func(vert bool) {
						a.splitSession(name, vert)
						a.moveTo(a.cur, line)
						a.cur.Follow = false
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
