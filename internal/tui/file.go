package tui

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
)

const fileLimit = 1 << 20

type fileSource struct {
	path   string
	base   fileSnapshot
	warned bool
}

type fileSnapshot struct {
	raw  string
	info fs.FileInfo
}

func (s fileSnapshot) text() string { return strings.ReplaceAll(s.raw, "\r\n", "\n") }

func (s fileSnapshot) sameText(other fileSnapshot) bool {
	return s.raw == other.raw && (s.info == nil) == (other.info == nil)
}

func readLocalFile(path string) (fileSnapshot, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileSnapshot{}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return fileSnapshot{}, fmt.Errorf("%s: not a regular file", path)
	}
	if info.Size() > fileLimit {
		return fileSnapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileLimit+1))
	if err != nil {
		return fileSnapshot{}, err
	}
	if len(data) > fileLimit {
		return fileSnapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	if !utf8.Valid(data) {
		return fileSnapshot{}, fmt.Errorf("%s: file is not valid UTF-8", path)
	}
	if strings.ContainsFunc(string(data), func(r rune) bool {
		return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
	}) {
		return fileSnapshot{}, fmt.Errorf("%s: binary file", path)
	}
	return fileSnapshot{string(data), info}, nil
}

func writeLocalFile(path, text string, disk fileSnapshot) (fileSnapshot, error) {
	mode := fs.FileMode(0o600)
	if disk.info != nil {
		mode = disk.info.Mode().Perm()
	}
	if strings.Contains(disk.raw, "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if len(text) > fileLimit {
		return fileSnapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".neoharness-*")
	if err != nil {
		return fileSnapshot{}, err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(text); err == nil {
		err = f.Chmod(mode)
	}
	info, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return fileSnapshot{}, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{text, info}, nil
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

// fileTarget resolves symlinks before replacing a file, including a link
// whose target does not exist yet.
func fileTarget(path string) (string, error) {
	for range 40 {
		target, err := filepath.EvalSymlinks(path)
		if !errors.Is(err, fs.ErrNotExist) {
			return target, err
		}
		link, err := os.Readlink(path)
		if err != nil {
			return path, nil
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(path), link)
		}
		path = link
	}
	return "", fmt.Errorf("%s: too many symlinks", path)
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
	var disk fileSnapshot
	if b == nil || mustExist {
		disk, err = readLocalFile(path)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		if mustExist && disk.info == nil {
			a.notify("document not found: "+path, a.th.Alert)
			return
		}
	}
	if b == nil {
		b = newBuffer(path, KindFile)
		b.Workspace = a.workspace
		b.Edit = newEditor(filepath.Base(path), disk.text())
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
	target, err := fileTarget(e.file.path)
	if err != nil {
		return err
	}
	disk, err := readLocalFile(target)
	if err != nil {
		return err
	}
	if !force && !disk.sameText(e.file.base) {
		a.closeDiff(e)
		a.showDiff(a.cur, target+" on disk", disk.text())
		e.file.base = disk
		a.notify("file changed on disk · do takes its change, ]c [c move, :w saves yours", a.th.Wait)
		return nil
	}
	text := e.Text()
	disk, err = writeLocalFile(target, text, disk)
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
		info, err := os.Stat(f.path)
		if errors.Is(err, fs.ErrNotExist) {
			info, err = nil, nil
		}
		if err == nil && sameFileStamp(info, f.base.info) {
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
		disk, err := readLocalFile(f.path)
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

func sameFileStamp(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (a *App) reloadFile(b *Buffer, disk fileSnapshot) {
	e := b.Edit
	f := e.file
	f.base, f.warned = disk, false
	if disk.text() == e.Text() && !e.Dirty {
		return
	}
	positions := map[*Window]pos{}
	for _, w := range a.root.windows() {
		if w.Buf == b {
			positions[w] = a.posAt(w, w.Cur, w.Col)
		}
	}
	next := newEditor(e.Name, disk.text())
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
