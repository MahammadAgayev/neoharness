package buffers

import (
	"path/filepath"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/buffers/internal/fileio"
)

// fileSource is the file under an Editor, as last read or written.
type fileSource struct {
	Path string
	base fileio.Snapshot
	// warned says the person knows that the file changed on disk.
	warned bool
}

func IsMarkdown(path string) bool { return strings.EqualFold(filepath.Ext(path), ".md") }

// OpenFile reads a file to edit it.
func OpenFile(path string) (*Editor, error) {
	disk, err := fileio.Read(path)
	if err != nil {
		return nil, err
	}
	e := NewEditor(filepath.Base(path), disk.Text())
	e.file = &fileSource{Path: path, base: disk}
	e.plain = !IsMarkdown(path)
	e.Shown, e.ShownTo = 0, 0
	return e, nil
}

// Path is the file's path, "" for a text with no file.
func (e *Editor) Path() string {
	if e.file == nil {
		return ""
	}
	return e.file.Path
}

// Plain says the text is not Markdown.
func (e *Editor) Plain() bool { return e.plain }

// GoTo puts the cursor on a line, from 1.
func (e *Editor) GoTo(line int) {
	e.Line, e.Off = min(line-1, len(e.Src)-1), 0
	e.Shown, e.ShownTo = e.Line, e.Line
}

// Write saves the text. When the file changed since it was read, and force is
// not set, it saves nothing and gives what is on disk; the next Write saves.
func (e *Editor) Write(force bool) (newer *Newer, err error) {
	target, err := fileio.Target(e.file.Path)
	if err != nil {
		return nil, err
	}
	disk, err := fileio.Read(target)
	if err != nil {
		return nil, err
	}
	if !force && !disk.SameText(e.file.base) {
		e.file.base = disk
		return &Newer{Path: target, Text: disk.Text()}, nil
	}
	text := e.Text()
	disk, err = fileio.Write(target, text, disk)
	if err != nil {
		return nil, err
	}
	e.file.base, e.saved, e.Dirty = disk, text, false
	e.file.warned = false
	return nil, nil
}

// Newer is a file on disk that is newer than the one read.
type Newer struct{ Path, Text string }

// Changed says the file on disk is not what was read. unsaved says the text
// has changes of its own, so it cannot just be read again.
func (e *Editor) Changed() (changed, unsaved bool) {
	if e.file == nil || e.file.base.Matches(e.file.Path) {
		if e.file != nil {
			e.file.warned = false
		}
		return false, false
	}
	return true, e.Dirty || e.diff != nil
}

// WarnOnce is true the first time since the file on disk last changed.
func (e *Editor) WarnOnce() bool {
	was := e.file.warned
	e.file.warned = true
	return !was
}

// Reload reads the file again. It gives e itself when the text is the same.
func (e *Editor) Reload() (*Editor, error) {
	disk, err := fileio.Read(e.file.Path)
	if err != nil {
		return nil, err
	}
	e.file.base, e.file.warned = disk, false
	if disk.Text() == e.Text() && !e.Dirty {
		return e, nil
	}
	next := NewEditor(e.Name, disk.Text())
	next.file, next.plain = e.file, e.plain
	return next, nil
}
