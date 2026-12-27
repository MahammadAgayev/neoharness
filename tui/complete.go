package tui

import "unicode"

// menuRows is how many completions show at once.
const menuRows = 8

// menu is the completion popup over the prompt: `/` commands at the start
// of the prompt, `@` sessions and files at the start of a word. Session rows
// carry a `#` so they stand out from files.
type menu struct {
	start pos // where the word with the sigil starts in the prompt
	sigil rune
	items []pickItem
	sel   int
}

// fetchCompletions asks the server in the background: a file list can take
// seconds in a large folder, and the prompt must not wait on it.
// query is the `@` word, for a folder with too many files to send.
func (a *App) fetchCompletions(b *Buffer, query string) {
	a.compBusy[b.Name] = true
	go func() {
		c, err := a.c.Completions(b.Workspace, b.Session, query)
		_ = a.s.PostEvent(evComplete{b.Name, c, err == nil})
	}()
}

// updateMenu matches the word before the cursor against the completions.
func (a *App) updateMenu() {
	old := a.menu
	a.menu = nil
	p := a.cur.Buf.Prompt
	if a.mode != modeInsert || p == nil {
		return
	}
	l, start := p.Src[p.Line], p.cursor()
	for start.off > 0 && !unicode.IsSpace(l[start.off-1]) {
		start.off--
	}
	if start != p.cursor() && start == a.menuShut {
		return
	}
	a.menuShut = noPos
	if start == p.cursor() {
		return
	}
	word := string(l[start.off+1 : p.Off])
	c := a.comps[a.cur.Buf.Name]
	var items []pickItem
	switch sigil := l[start.off]; {
	case sigil == '/' && start == pos{}:
		for _, s := range c.Commands {
			items = append(items, pickItem{glyph: Span{"/", a.th.Fg3}, label: s, note: flatten(c.CommandHelp[s])})
		}
	case sigil == '@':
		// A folder with too many files is searched as the word changes, one
		// search at a time; the last results show meanwhile.
		if c.Many && word != c.Query && !a.compBusy[a.cur.Buf.Name] {
			a.fetchCompletions(a.cur.Buf, word)
		}
		// Sessions first: fuzzy keeps this order between equal scores.
		for _, s := range c.Sessions {
			items = append(items, pickItem{glyph: Span{"#", a.th.Accent}, label: s})
		}
		for _, s := range c.Files {
			items = append(items, pickItem{label: s})
		}
	}
	m := &menu{start: start, sigil: l[start.off], items: fuzzy(items, word)}
	if len(m.items) == 0 {
		return
	}
	if old != nil && old.start == m.start {
		m.sel = min(old.sel, len(m.items)-1)
	}
	a.menu = m
}

// menuKey handles the keys the popup takes while it shows, and reports
// whether it took k. <Esc> closes it until the next word.
func (a *App) menuKey(k string) bool {
	m := a.menu
	if m == nil {
		return false
	}
	switch k {
	case "<C-n>", "<Down>":
		m.sel = (m.sel + 1) % len(m.items)
	case "<C-p>", "<Up>":
		m.sel = (m.sel - 1 + len(m.items)) % len(m.items)
	case "<Tab>", "<CR>":
		p := a.cur.Buf.Prompt
		p.remove(m.start, p.cursor())
		p.insertText(string(m.sigil) + m.items[m.sel].label + " ")
		a.menu = nil
	case "<Esc>":
		a.menuShut = m.start
		a.menu = nil
	default:
		return false
	}
	return true
}
