// Package fileio reads and writes the editor's local text files.
package fileio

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

// Snapshot holds the raw text and file stamp from one read or write.
type Snapshot struct {
	raw  string
	info fs.FileInfo
}

// Exists reports whether the file was present when read.
func (s Snapshot) Exists() bool { return s.info != nil }

// Text gives the editor text with LF line endings.
func (s Snapshot) Text() string { return strings.ReplaceAll(s.raw, "\r\n", "\n") }

// SameText compares the raw text and distinguishes a missing file from an empty one.
func (s Snapshot) SameText(other Snapshot) bool {
	return s.raw == other.raw && (s.info == nil) == (other.info == nil)
}

// Read returns an empty snapshot for a missing file.
func Read(path string) (Snapshot, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return Snapshot{}, fmt.Errorf("%s: not a regular file", path)
	}
	if info.Size() > fileLimit {
		return Snapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileLimit+1))
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > fileLimit {
		return Snapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	if !utf8.Valid(data) {
		return Snapshot{}, fmt.Errorf("%s: file is not valid UTF-8", path)
	}
	if strings.ContainsFunc(string(data), func(r rune) bool {
		return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
	}) {
		return Snapshot{}, fmt.Errorf("%s: binary file", path)
	}
	return Snapshot{string(data), info}, nil
}

// Write replaces the file, keeping the permissions and line endings from disk.
func Write(path, text string, disk Snapshot) (Snapshot, error) {
	mode := fs.FileMode(0o600)
	if disk.info != nil {
		mode = disk.info.Mode().Perm()
	}
	if strings.Contains(disk.raw, "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if len(text) > fileLimit {
		return Snapshot{}, fmt.Errorf("%s: file is over 1 MB", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".neoharness-*")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(text); err == nil {
		err = f.Chmod(mode)
	}
	info, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return Snapshot{}, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{text, info}, nil
}

// Target resolves symlinks before replacing a file, including a link
// whose target does not exist yet.
func Target(path string) (string, error) {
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

func sameFileStamp(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// Matches reports whether the file still has the snapshot's identity, size and
// modification time, without reading its contents.
func (s Snapshot) Matches(path string) bool {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		info, err = nil, nil
	}
	return err == nil && sameFileStamp(info, s.info)
}
