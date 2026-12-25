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
	run    func()
	// split opens the row in a split, right of the window (vert) or above
	// it: <C-v> and <C-x>, as in Telescope.
	split func(vert bool)
	// thread is set on a row that is a thread, so <C-d> can delete it.
	thread string
	// wait is set on a row of the focus list, so <C-d> can dismiss it, and
	// done on one that left the list while the picker is open.
	wait string
	done bool
}

// picker is a floating fuzzy finder.
type picker struct {
	title  string
	query  []rune
	sel    int
	items  []pickItem
	source func(q string) []pickItem
	// all is how many rows the picker has before a query; its box fits them.
	all int
	// waits says the picker is the focus list, which follows the hub.
	waits bool
}

func (a *App) openPicker(title string, source func(q string) []pickItem) {
	a.picker = &picker{title: title, source: source}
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
		var run func()
		if p.sel < len(p.items) {
			run = p.items[p.sel].run
		}
		a.closePicker()
		if run != nil {
			run()
		}
	case "<C-d>":
		if p.sel >= len(p.items) {
			break
		}
		switch it := p.items[p.sel]; {
		case it.wait != "" && !it.done:
			a.dismissWait(it.wait)
		case it.thread != "":
			a.closePicker()
			a.askDelete(it.thread)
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
	case "<BS>":
		if len(p.query) > 0 {
			p.query = p.query[:len(p.query)-1]
			p.refresh()
		}
	case "<C-u>":
		p.query = nil
		p.refresh()
	case "<Space>":
		p.query = append(p.query, ' ')
		p.refresh()
	default:
		if ev.Key() == tcell.KeyRune {
			p.query = append(p.query, ev.Rune())
			p.refresh()
		}
	}
}

func (p *picker) refresh() {
	p.items = p.source(string(p.query))
	p.sel = 0
}

func (a *App) closePicker() {
	a.picker = nil
	a.mode = modeNormal
}

func (a *App) threadItems() []pickItem {
	var items []pickItem
	for _, n := range a.allThreads() {
		v, ok := a.threads[n]
		if !ok {
			continue
		}
		it := a.threadItem(v)
		it.label = n
		items = append(items, it)
	}
	return items
}

// goThread shows a thread of the project.
func (a *App) goThread(workspace, thread string) {
	if workspace == a.workspace {
		a.showThread(thread)
	}
}

func (a *App) threadItem(v model.ThreadView) pickItem {
	name := v.Name
	return pickItem{
		glyph:  Span{stateGlyph(v.State), a.th.state(v.State)},
		detail: a.threadDetail(v),
		run:    func() { a.showThread(name) },
		split:  func(vert bool) { a.splitThread(name, vert) },
		thread: name,
	}
}

func (a *App) threadDetail(v model.ThreadView) string {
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
			detail: fmt.Sprintf("%s · %s · v%d", art.Title, art.Thread, art.Version),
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

// pickThreads picks a thread of the project, resolved ones too.
func (a *App) pickThreads() {
	if a.workspace == "" {
		a.notify(noProject, a.th.Fg3)
		return
	}
	items := a.threadItems()
	a.openPicker("threads", func(q string) []pickItem { return fuzzy(items, q) })
}

// notificationsShown is how many journal entries the notifications list
// reads.
const notificationsShown = 300

// pickMessages lists what happened in the project, newest first, from
// the hub's journals, so it outlives the TUI: turns that ended, questions,
// permission requests, failures, notices, threads opened and resolved. A
// row opens its thread.
func (a *App) pickMessages() {
	es, err := a.c.Journal(notificationsShown)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	th := a.th
	var items []pickItem
	for _, e := range es {
		if e.Workspace != a.workspace {
			continue
		}
		var glyph Span
		text := e.Text
		switch e.Kind {
		case model.JournalTurn:
			if e.Level < model.LevelNotice {
				continue
			}
			glyph = Span{"✓", th.Done}
			if text == "" {
				text = "finished a turn"
			}
		case model.JournalFailed:
			glyph = Span{"✗", th.Alert}
		case model.JournalAsked:
			glyph, text = Span{"◆", th.Wait}, "asks: "+text
		case model.JournalPermission:
			glyph, text = Span{"◆", th.Wait}, "needs permission · "+text
		case model.JournalNotice:
			glyph = Span{"↗", th.Run}
			if e.NeedsYou {
				glyph = Span{"↗", th.Wait}
			}
		case model.JournalOpened:
			glyph, text = Span{"+", th.Accent}, "opened"
		case model.JournalResolved:
			glyph, text = Span{"✓", th.Fg3}, "resolved"
		case model.JournalReopened:
			glyph, text = Span{"↺", th.Run}, "reopened"
		default:
			continue
		}
		items = append(items, pickItem{
			glyph:  glyph,
			label:  e.Thread,
			detail: e.At.Local().Format("15:04") + "  " + text,
			run:    func() { a.goThread(e.Workspace, e.Thread) },
		})
	}
	if len(items) == 0 {
		a.notify("no messages yet", th.Fg3)
		return
	}
	a.openPicker("messages", func(q string) []pickItem { return fuzzy(items, q) })
}

func (a *App) pickBuffers() {
	var items []pickItem
	if a.workspace != "" {
		items = append(a.threadItems(), a.artifactItems()...)
		if a.threadsBuf != nil {
			b := a.threadsBuf
			items = append(items, pickItem{glyph: Span{"≡", a.th.Fg3}, label: "threads", detail: b.Name, run: func() { a.showBuf(a.cur, b) },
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
		for _, n := range a.allThreads() {
			b := a.chat(n)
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
				v := a.threads[n]
				items = append(items, pickItem{
					glyph:  Span{stateGlyph(v.State), a.th.state(v.State)},
					label:  n,
					detail: detail,
					run: func() {
						a.showThread(name)
						a.moveTo(a.cur, line)
						a.cur.Follow = false
					},
					split: func(vert bool) {
						a.splitThread(name, vert)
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
}
