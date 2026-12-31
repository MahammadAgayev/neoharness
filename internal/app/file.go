package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

func (a *App) filePath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path[1:], "/"))
	}
	if !filepath.IsAbs(path) {
		dir := a.dir
		if p, _ := a.srv.project(); p.Pin != "" {
			dir = p.Pin
		}
		path = filepath.Join(dir, path)
	}
	return filepath.Abs(path)
}

func (a *App) completeFile(path string) []string {
	cut := strings.LastIndex(path, "/") + 1
	prefix, name := path[:cut], path[cut:]
	dir, err := a.filePath(prefix)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var paths []string
	for _, ent := range entries {
		if !strings.HasPrefix(ent.Name(), name) {
			continue
		}
		p := prefix + ent.Name()
		if info, err := os.Stat(filepath.Join(dir, ent.Name())); err == nil && info.IsDir() {
			p += "/"
		}
		paths = append(paths, p)
	}
	return paths
}

var markdownPath = regexp.MustCompile(`(?i)[\pL\pN_./~\\-]+\.md(?::[0-9]+)?`)

func nameByte(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' }

// openMarkdownAt checks the tool's file metadata first, then a path under
// the cursor in the row's text.
func (a *App) openMarkdownAt(l styled.Line) bool {
	w := a.ed.Cur
	if w.Buf.Kind != buffers.KindTool && w.Buf.Kind != buffers.KindChat {
		return false
	}
	if w.Buf.Kind == buffers.KindTool && buffers.IsMarkdown(l.Item) {
		a.openFile(l.Item, max(l.Src, 1))
		return true
	}
	path, line, ok := markdownAt(l, w.Col)
	if ok {
		a.openFile(path, line)
	}
	return ok
}

// markdownAt is the Markdown file a row names at a column, and its line.
func markdownAt(l styled.Line, at int) (path string, line int, ok bool) {
	text := l.Text()
	col := at - l.PrefixWidth()
	for _, loc := range markdownPath.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if col < styled.Width(text[:start]) || col >= styled.Width(text[:end]) ||
			start > 0 && text[start-1] == ':' || end < len(text) && (nameByte(text[end]) || text[end] == '/') {
			continue
		}
		path, number, _ := strings.Cut(text[start:end], ":")
		line, _ := strconv.Atoi(number)
		return path, line, true
	}
	return "", 0, false
}

func (a *App) openFile(path string, line int) {
	path, err := a.filePath(path)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b := a.bufs[path]
	if b == nil {
		e, err := buffers.OpenFile(path)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		b = buffers.New(path, buffers.KindFile, e)
		b.Workspace = a.srv.workspace
		a.bufs[path] = b
	}
	if line > 0 {
		b.Edit().GoTo(line)
	}
	a.ed.ShowBuf(a.ed.Cur, b)
	a.ed.Mode = editor.ModeNormal
}

func (a *App) saveFile(e *buffers.Editor, force bool) error {
	newer, err := e.Write(force)
	if err != nil {
		return err
	}
	a.closeDiff(e)
	if newer != nil {
		a.showDiff(a.ed.Cur, newer.Path+" on disk", newer.Text)
		a.notify("file changed on disk · do takes its change, ]c [c move, :w saves yours", a.th.Wait)
		return nil
	}
	a.notify("saved "+e.Name, a.th.Fg2)
	return nil
}

const fileCheckEvery = time.Second

func (a *App) checkFiles() {
	seen := map[*buffers.Editor]bool{}
	for _, w := range a.ed.Root.Windows() {
		e := w.Buf.Edit()
		if e == nil || seen[e] {
			continue
		}
		seen[e] = true
		changed, unsaved := e.Changed()
		if !changed {
			continue
		}
		if unsaved {
			if e.WarnOnce() {
				a.notify(e.Name+" changed on disk · :w compares, :e! reloads", a.th.Wait)
			}
			continue
		}
		if err := a.reloadFile(w.Buf); err != nil && e.WarnOnce() {
			a.notify(err.Error(), a.th.Alert)
		}
	}
}

// reloadFile reads a buffer's file again and ends its diff; each window keeps
// its place.
func (a *App) reloadFile(b *buffers.Buffer) error {
	e := b.Edit()
	next, err := e.Reload()
	if err != nil {
		return err
	}
	a.closeDiff(e)
	if next == e {
		return nil
	}
	positions := map[*editor.Window]buffers.Pos{}
	for _, w := range a.ed.Root.Windows() {
		if w.Buf == b {
			positions[w] = a.ed.PosAt(w, w.Cur, w.Col)
		}
	}
	b.Content = next
	setCursor := func(w *editor.Window, p buffers.Pos) {
		next.ShowAt(p)
		w.Vmode = 0
		a.ed.ToWindow(w)
	}
	for w, p := range positions {
		if w != a.ed.Cur {
			setCursor(w, p)
		}
	}
	if p, ok := positions[a.ed.Cur]; ok {
		if a.ed.Mode == editor.ModeInsert {
			p = e.Cursor()
		} else if a.ed.Mode == editor.ModeVisual {
			a.ed.Mode = editor.ModeNormal
		}
		setCursor(a.ed.Cur, p)
	}
	a.sched.dirty = true
	return nil
}

// dropEdit reloads a file from disk and closes its conflict diff.
func (a *App) dropEdit() {
	if err := a.reloadFile(a.ed.Cur.Buf); err != nil {
		a.notify(err.Error(), a.th.Alert)
	}
}

func (a *App) saveEdit(force bool) bool {
	e := a.ed.Cur.Buf.Edit()
	if err := a.saveFile(e, force); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return false
	}
	return !e.InDiff()
}

// takeBack is u in a chat with an empty prompt, as Esc in Claude Code: the
// person's last message comes back to the prompt while the agent has not
// answered it. A queued one leaves the queue; one whose turn runs stops it
// and leaves the transcript. It reports whether there was such a message.
func (a *App) takeBack(w *editor.Window) bool {
	b := w.Buf
	var text string
	var err error
	queued, waits := b.Chat().Queued()
	said, last := b.Chat().LastSaid()
	switch {
	case waits:
		text, err = queued.Text, a.srv.Unqueue(b.Workspace, b.Session, queued.At)
	case last && a.srv.sessions[b.Session].Allows(protocol.CanTakeBack):
		text, err = said, a.srv.TakeBack(b.Workspace, b.Session)
	default:
		return false
	}
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return true
	}
	b.Prompt().TakeBack(text)
	if w.InPrompt {
		a.ed.LeavePrompt(w)
	}
	a.ed.EnterPrompt(w)
	w.Follow = true
	return true
}
