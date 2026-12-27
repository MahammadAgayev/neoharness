package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/tui/internal/fileio"
)

type fileSource struct {
	path   string
	base   fileio.Snapshot
	warned bool
}

func isMarkdown(path string) bool { return strings.EqualFold(filepath.Ext(path), ".md") }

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
func (a *App) openMarkdownAt(l Line) bool {
	w := a.cur
	if w.Buf.Kind != KindTool && w.Buf.Kind != KindChat {
		return false
	}
	if w.Buf.Kind == KindTool && isMarkdown(l.Item) {
		a.openFile(l.Item, max(l.Src, 1))
		return true
	}
	text := l.Text()
	col := w.Col - l.prefixWidth()
	for _, loc := range markdownPath.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if col < width(text[:start]) || col >= width(text[:end]) ||
			start > 0 && text[start-1] == ':' || end < len(text) && (nameByte(text[end]) || text[end] == '/') {
			continue
		}
		path, number, _ := strings.Cut(text[start:end], ":")
		line, _ := strconv.Atoi(number)
		a.openFile(path, line)
		return true
	}
	return false
}

// openArtifactRow opens a document linked from a saved transcript.
func (a *App) openArtifactRow(l Line) bool {
	b := a.cur.Buf
	if l.Block < 0 || l.Block >= len(b.blocks) || b.blocks[l.Block].kind != bArtifact {
		return false
	}
	name := b.blocks[l.Block].art.Detail
	if protocol.ValidName(b.Workspace) != nil || protocol.ValidName(name) != nil {
		a.notify("invalid document link", a.th.Alert)
		return true
	}
	path := filepath.Join(serverapi.Home(), "workspaces", b.Workspace, "artifacts", name+".md")
	a.openFilePath(path, 0, true)
	return true
}

func (a *App) openFile(path string, line int) {
	a.openFilePath(path, line, false)
}

func (a *App) openFilePath(path string, line int, mustExist bool) {
	path, err := a.filePath(path)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b := a.bufs[path]
	var disk fileio.Snapshot
	if b == nil || mustExist {
		disk, err = fileio.Read(path)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		if mustExist && !disk.Exists() {
			a.notify("document not found: "+path, a.th.Alert)
			return
		}
	}
	if b == nil {
		b = newBuffer(path, KindFile)
		b.Workspace = a.workspace
		b.Edit = newEditor(filepath.Base(path), disk.Text())
		b.Edit.file = &fileSource{path: path, base: disk}
		b.Edit.plain = !isMarkdown(path)
		b.Edit.shown, b.Edit.shownTo = 0, 0
		a.bufs[path] = b
	}
	if line > 0 {
		b.Edit.Line, b.Edit.Off = min(line-1, len(b.Edit.Src)-1), 0
		b.Edit.shown, b.Edit.shownTo = b.Edit.Line, b.Edit.Line
	}
	a.showBuf(a.cur, b)
	a.mode = modeNormal
}

func (a *App) saveFile(e *Editor, force bool) error {
	target, err := fileio.Target(e.file.path)
	if err != nil {
		return err
	}
	disk, err := fileio.Read(target)
	if err != nil {
		return err
	}
	if !force && !disk.SameText(e.file.base) {
		a.closeDiff(e)
		a.showDiff(a.cur, target+" on disk", disk.Text())
		e.file.base = disk
		a.notify("file changed on disk · do takes its change, ]c [c move, :w saves yours", a.th.Wait)
		return nil
	}
	text := e.Text()
	disk, err = fileio.Write(target, text, disk)
	if err != nil {
		return err
	}
	e.file.base, e.saved, e.Dirty = disk, text, false
	e.file.warned = false
	a.closeDiff(e)
	a.notify("saved "+e.Name, a.th.Fg2)
	return nil
}

const fileCheckEvery = time.Second

func (a *App) checkFiles() {
	wins := a.root.windows()
	seen := map[*Editor]bool{}
	for _, w := range wins {
		e := w.Buf.Edit
		if e == nil || e.file == nil || seen[e] {
			continue
		}
		seen[e] = true
		f := e.file
		if f.base.Matches(f.path) {
			f.warned = false
			continue
		}
		if e.Dirty || e.diff != nil {
			if !f.warned {
				a.notify(e.Name+" changed on disk · :w compares, :e! reloads", a.th.Wait)
				f.warned = true
			}
			continue
		}
		disk, err := fileio.Read(f.path)
		if err != nil {
			if !f.warned {
				a.notify(err.Error(), a.th.Alert)
				f.warned = true
			}
			continue
		}
		a.reloadFile(w.Buf, disk)
	}
}

func (a *App) reloadFile(b *Buffer, disk fileio.Snapshot) {
	e := b.Edit
	f := e.file
	f.base, f.warned = disk, false
	if disk.Text() == e.Text() && !e.Dirty {
		return
	}
	positions := map[*Window]pos{}
	for _, w := range a.root.windows() {
		if w.Buf == b {
			positions[w] = a.posAt(w, w.Cur, w.Col)
		}
	}
	next := newEditor(e.Name, disk.Text())
	next.file, next.plain = f, e.plain
	b.Edit = next
	setCursor := func(w *Window, p pos) {
		next.Line, next.Off = p.line, p.off
		next.shown = min(p.line, len(next.Src)-1)
		next.shownTo = next.shown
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
			p = e.cursor()
		} else if a.mode == modeVisual {
			a.mode = modeNormal
		}
		setCursor(a.cur, p)
	}
	a.dirty = true
}
