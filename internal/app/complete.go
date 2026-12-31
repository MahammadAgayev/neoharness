package app

import (
	"slices"
	"time"
	"unicode"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// menuRows is how many completions show at once.
const menuRows = 8

const mentionSessionsTTL = 10 * time.Second

type sessionMention struct {
	workspace, label, reply string
}

// mentionList is the @ menu's short-lived list of sessions in other projects.
type mentionList struct {
	sessions []sessionMention
	read     time.Time
	busy     bool
}

type evMentionSessions struct {
	sessions []sessionMention
	err      error
}

func (evMentionSessions) When() time.Time { return time.Now() }

// menu is the completion popup over the prompt: `/` commands at the start
// of the prompt, `@` sessions and files at the start of a word. Session rows
// carry a `#` so they stand out from files.
type menu struct {
	start buffers.Pos // where the word with the sigil starts in the prompt
	sigil rune
	items []pickItem
	sel   int
}

// fetchCompletions asks the server in the background: a file list can take
// seconds in a large folder, and the prompt must not wait on it.
// query is the `@` word, for a folder with too many files to send.
func (a *App) fetchCompletions(b *buffers.Buffer, query string) {
	a.compBusy[b.Name] = true
	go func() {
		c, err := a.srv.Completions(b.Workspace, b.Session, query)
		a.s.Post(evComplete{b.Name, c, err == nil})
	}()
}

func (a *App) fetchMentionSessions() {
	now := a.now()
	if a.mentions.busy || now.Sub(a.mentions.read) < mentionSessionsTTL {
		return
	}
	a.mentions.busy = true
	a.mentions.read = now
	go func() {
		workspaces, err := a.srv.Workspaces()
		if err != nil {
			a.s.Post(evMentionSessions{err: err})
			return
		}
		var sessions []sessionMention
		for _, ws := range workspaces {
			views, err := a.srv.Sessions(ws.Name)
			if err != nil {
				continue
			}
			for _, v := range views {
				sessions = append(sessions, sessionMention{
					workspace: ws.Name,
					label:     ws.Shown() + "/" + v.Name,
					reply:     styled.Flatten(v.Reply),
				})
			}
		}
		a.s.Post(evMentionSessions{sessions: sessions})
	}()
}

func (a *App) mentionItems(word string) []pickItem {
	b := a.ed.Cur.Buf
	c := a.comps[b.Name]
	a.fetchMentionSessions()
	// A large folder has one search in flight. Keep its last results meanwhile.
	if c.Many && word != c.Query && !a.compBusy[b.Name] {
		a.fetchCompletions(b, word)
	}
	sessionGlyph := styled.Span{Text: "#", Style: a.th.Accent}
	var local, remote []pickItem
	for _, name := range c.Sessions {
		local = append(local, pickItem{glyph: sessionGlyph, label: name})
	}
	for _, path := range c.Files {
		local = append(local, pickItem{label: path})
	}
	for _, s := range a.mentions.sessions {
		if s.workspace == b.Workspace {
			continue
		}
		it := pickItem{glyph: sessionGlyph, label: s.label, note: "session name only"}
		if s.reply != "" {
			it.note = "quote latest reply"
			it.value = "From " + s.label + ": “" + s.reply + "”"
		}
		remote = append(remote, it)
	}
	return append(fuzzy(local, word), fuzzy(remote, word)...)
}

// updateMenu matches the word before the cursor against the completions.
func (a *App) updateMenu() {
	old := a.menu
	a.menu = nil
	p := a.ed.Cur.Buf.Prompt()
	if a.ed.Mode != editor.ModeInsert || p == nil {
		return
	}
	l, start := p.Src[p.Line], p.Cursor()
	for start.Off > 0 && !unicode.IsSpace(l[start.Off-1]) {
		start.Off--
	}
	if start != p.Cursor() && start == a.menuShut {
		return
	}
	a.menuShut = editor.NoPos
	if start == p.Cursor() {
		return
	}
	word := string(l[start.Off+1 : p.Off])
	m := &menu{start: start, sigil: l[start.Off]}
	switch {
	case m.sigil == '/' && start == buffers.Pos{}:
		c := a.comps[a.ed.Cur.Buf.Name]
		var items []pickItem
		for _, s := range c.Commands {
			items = append(items, pickItem{glyph: styled.Span{Text: "/", Style: a.th.Fg3}, label: s, note: styled.Flatten(c.CommandHelp[s])})
		}
		m.items = fuzzy(items, word)
	case m.sigil == '@':
		m.items = a.mentionItems(word)
	default:
		return
	}
	if len(m.items) == 0 {
		return
	}
	if old != nil && old.start == m.start {
		selected := old.items[old.sel]
		if i := slices.IndexFunc(m.items, func(it pickItem) bool {
			return it.label == selected.label && it.glyph.Text == selected.glyph.Text
		}); i >= 0 {
			m.sel = i
		}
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
		p := a.ed.Cur.Buf.Prompt()
		it := m.items[m.sel]
		text := it.value
		if text == "" {
			text = string(m.sigil) + it.label
		}
		p.Remove(m.start, p.Cursor())
		p.InsertText(text + " ")
		a.menu = nil
	case "<Esc>":
		a.menuShut = m.start
		a.menu = nil
	default:
		return false
	}
	return true
}
