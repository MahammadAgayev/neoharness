package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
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
		for _, w := range a.workspaces {
			if w.Name == a.workspace && w.Pin != "" {
				dir = w.Pin
				break
			}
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
	w := a.cur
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
		b.Workspace = a.workspace
		a.bufs[path] = b
	}
	if line > 0 {
		b.Edit().GoTo(line)
	}
	a.showBuf(a.cur, b)
	a.mode = modeNormal
}

func (a *App) saveFile(e *buffers.Editor, force bool) error {
	newer, err := e.Write(force)
	if err != nil {
		return err
	}
	a.closeDiff(e)
	if newer != nil {
		a.showDiff(a.cur, newer.Path+" on disk", newer.Text)
		a.notify("file changed on disk · do takes its change, ]c [c move, :w saves yours", a.th.Wait)
		return nil
	}
	a.notify("saved "+e.Name, a.th.Fg2)
	return nil
}

const fileCheckEvery = time.Second

func (a *App) checkFiles() {
	seen := map[*buffers.Editor]bool{}
	for _, w := range a.root.windows() {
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
	positions := map[*Window]buffers.Pos{}
	for _, w := range a.root.windows() {
		if w.Buf == b {
			positions[w] = a.posAt(w, w.Cur, w.Col)
		}
	}
	b.Content = next
	setCursor := func(w *Window, p buffers.Pos) {
		next.ShowAt(p)
		w.vmode = 0
		a.toWindow(w)
	}
	for w, p := range positions {
		if w != a.cur {
			setCursor(w, p)
		}
	}
	if p, ok := positions[a.cur]; ok {
		if a.mode == modeInsert {
			p = e.Cursor()
		} else if a.mode == modeVisual {
			a.mode = modeNormal
		}
		setCursor(a.cur, p)
	}
	a.dirty = true
	return nil
}
