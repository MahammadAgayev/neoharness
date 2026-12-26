package workspace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Migrate brings data an older neoharness wrote up to date. Each step does
// nothing when its data is already new, so it runs on every start.
func Migrate() error {
	if err := migrateProjects(); err != nil {
		return err
	}
	return migrateSessions()
}

// migrateProjects moves data from before workspaces were called projects: the
// projects folder becomes the workspaces folder and each project.json becomes
// workspace.json. A projects symlink stays behind, because an unpinned
// coordinator runs inside that folder and Claude finds its session by the
// path it ran in.
func migrateProjects() error {
	root := Root()
	old := filepath.Join(filepath.Dir(root), "projects")
	fi, err := os.Lstat(old)
	if err != nil || !fi.IsDir() {
		return nil
	}
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("both %s and %s exist; move your data into one", old, root)
	}
	if err := os.Rename(old, root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from := filepath.Join(root, e.Name(), "project.json")
		if _, err := os.Stat(from); err == nil {
			if err := os.Rename(from, workspaceFile(e.Name())); err != nil {
				return err
			}
		}
	}
	return linkDir(filepath.Base(root), old)
}

// migrateSessions moves data from before sessions were called threads: in
// each workspace the threads folder becomes sessions, each thread.json
// becomes session.json, and the "thread" keys and values become "session".
// The folder is renamed last, so a crash before it redoes the whole step. A
// threads symlink stays behind, because agents were given paths of images
// inside it.
func migrateSessions() error {
	entries, err := os.ReadDir(Root())
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := migrateWorkspaceSessions(Dir(e.Name())); err != nil {
			return fmt.Errorf("workspace %s: %w", e.Name(), err)
		}
	}
	return nil
}

func migrateWorkspaceSessions(dir string) error {
	old, now := filepath.Join(dir, "threads"), filepath.Join(dir, "sessions")
	if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
		return nil
	}
	if _, err := os.Stat(now); err == nil {
		return fmt.Errorf("both %s and %s exist; move your data into one", old, now)
	}
	sessions, err := os.ReadDir(old)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		from := filepath.Join(old, s.Name(), "thread.json")
		if _, err := os.Stat(from); err != nil {
			continue
		}
		if err := renameKeys(from, 0o600, map[string]string{"sessionId": "conversation"}); err != nil {
			return err
		}
		if err := os.Rename(from, filepath.Join(old, s.Name(), "session.json")); err != nil {
			return err
		}
	}
	thread := map[string]string{"thread": "session"}
	if err := renameKeys(filepath.Join(dir, "workspace.json"), 0o644, map[string]string{"threads": "sessions"}); err != nil {
		return err
	}
	artifacts, _ := filepath.Glob(filepath.Join(dir, "artifacts", "*.json"))
	for _, a := range artifacts {
		if err := renameKeys(a, 0o644, thread); err != nil {
			return err
		}
	}
	for _, log := range []string{"journal.jsonl", "news.jsonl", "costs.jsonl"} {
		if err := renameLineKeys(filepath.Join(dir, log), thread); err != nil {
			return err
		}
	}
	if err := os.Rename(old, now); err != nil {
		return err
	}
	return linkDir("sessions", old)
}

// renameKeys renames the top-level keys of a JSON file; a missing file is
// left alone. A role of "thread" becomes "session" too.
func renameKeys(path string, mode os.FileMode, keys map[string]string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	out, err := renameObject(data, keys)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var b bytes.Buffer
	if err := json.Indent(&b, out, "", "  "); err != nil {
		return err
	}
	return writeFile(path, append(b.Bytes(), '\n'), mode)
}

// renameLineKeys renames the keys of each line of a JSON lines file. A line
// that is not an object stays as it is, as the readers skip it.
func renameLineKeys(path string, keys map[string]string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var b bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, len(data)+1)
	for sc.Scan() {
		line := sc.Bytes()
		if out, err := renameObject(line, keys); err == nil {
			line = out
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return writeFile(path, b.Bytes(), 0o644)
}

func renameObject(data []byte, keys map[string]string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	for from, to := range keys {
		if v, ok := m[from]; ok {
			if _, taken := m[to]; !taken {
				m[to] = v
			}
			delete(m, from)
		}
	}
	if string(m["role"]) == `"thread"` {
		m["role"] = json.RawMessage(`"session"`)
	}
	return json.Marshal(m)
}
