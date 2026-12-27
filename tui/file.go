package tui

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const fileLimit = 1 << 20

type fileSource struct {
	path string
	base fileSnapshot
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

func writeLocalFile(path, text string, disk fileSnapshot) (err error) {
	mode := fs.FileMode(0o600)
	if disk.info != nil {
		mode = disk.info.Mode().Perm()
	}
	if strings.Contains(disk.raw, "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if len(text) > fileLimit {
		return fmt.Errorf("%s: file is over 1 MB", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".neoharness-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(text); err == nil {
		err = f.Chmod(mode)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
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

func (a *App) openFile(path string, line int) {
	path, err := a.filePath(path)
	if err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	b := a.bufs[path]
	if b == nil {
		disk, err := readLocalFile(path)
		if err != nil {
			a.notify(err.Error(), a.th.Alert)
			return
		}
		b = newBuffer(path, KindFile)
		b.Workspace = a.workspace
		b.Edit = newEditor(filepath.Base(path), disk.text(), 0)
		b.Edit.file = &fileSource{path: path, base: disk}
		b.Edit.plain = !isMarkdown(path)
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
		a.showDiff(a.cur, target+" on disk", disk.text(), diffMode{})
		e.file.base = disk
		a.notify("file changed on disk · do takes its change, ]c [c move, :w saves yours", a.th.Wait)
		return nil
	}
	text := e.Text()
	if err := writeLocalFile(target, text, disk); err != nil {
		return err
	}
	disk, err = readLocalFile(target)
	if err != nil {
		return err
	}
	e.file.base, e.saved, e.Dirty = disk, text, false
	a.closeDiff(e)
	a.notify("saved "+e.Name, a.th.Fg2)
	return nil
}
