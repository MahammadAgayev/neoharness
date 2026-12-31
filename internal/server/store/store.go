// Package store records workspaces, their sessions, and session transcripts on
// disk under ~/.neoharness/workspaces/.
//
// The server is the only writer. Files are written whole through a temp file and
// a rename, so a crash leaves either the old version or the new one, never a
// torn file. Transcripts are append-only JSON lines.
package store

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// Root is the folder that holds every workspace. It follows NEOHARNESS_HOME like
// the run folders do.
func Root() string {
	if h := os.Getenv("NEOHARNESS_HOME"); h != "" {
		return filepath.Join(h, "workspaces")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".neoharness", "workspaces")
	}
	return filepath.Join(home, ".neoharness", "workspaces")
}

// Dir is a workspace's folder.
func Dir(name string) string { return filepath.Join(Root(), name) }

// DataDir is the absolute workspace path used by plugin callbacks.
func DataDir(name string) string {
	if name == "" {
		return ""
	}
	path, _ := filepath.Abs(Dir(name))
	return path
}

func workspaceFile(name string) string { return filepath.Join(Dir(name), "workspace.json") }

// SessionDir is a session's folder.
func SessionDir(workspace, session string) string {
	return filepath.Join(Dir(workspace), "sessions", session)
}

func imageDir(workspace, session string) string {
	return filepath.Join(SessionDir(workspace, session), "images")
}

var imageNameRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// SaveImage keeps an image a session was sent, named by its content, and
// returns the name. The caller checked it with protocol.ImageType.
func SaveImage(workspace, session string, data []byte) (string, error) {
	dir := imageDir(workspace, session)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:16])
	return name, writeFile(filepath.Join(dir, name), data, 0o600)
}

// Image reads an image SaveImage kept.
func Image(workspace, session, name string) ([]byte, error) {
	// The name comes from session.json; a path in it would read other files.
	if !imageNameRE.MatchString(name) {
		return nil, fmt.Errorf("bad image name %q", name)
	}
	return os.ReadFile(filepath.Join(imageDir(workspace, session), name))
}

// MaxToolOutput is the most of a tool's output kept. A longer one keeps its
// start and its end, where a build or test run says what went wrong.
const MaxToolOutput = 256 << 10

// toolFile is named by a hash of the call's id: each agent has its own id
// format, and a path in one would write other files.
func toolFile(workspace, session, id string) (string, error) {
	if id == "" {
		return "", errors.New("a tool call with no id")
	}
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(SessionDir(workspace, session), "tools", hex.EncodeToString(sum[:16])+".json"), nil
}

// SaveTool keeps a tool call's result, with its output cut to MaxToolOutput.
func SaveTool(workspace, session string, r protocol.ToolResult) error {
	path, err := toolFile(workspace, session, r.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	r.Output, r.Cut = cutMiddle(r.Output, MaxToolOutput)
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeFile(path, data, 0o600)
}

// Tool reads a result SaveTool kept. A call with none, as in a transcript
// from before results were kept, is os.ErrNotExist.
func Tool(workspace, session, id string) (protocol.ToolResult, error) {
	var r protocol.ToolResult
	path, err := toolFile(workspace, session, id)
	if err != nil {
		return r, err
	}
	return r, readJSON(path, &r)
}

// cutMiddle keeps the first and last max/2 bytes of s, on rune bounds, and
// says how many bytes it cut.
func cutMiddle(s string, max int) (string, int) {
	if len(s) <= max {
		return s, 0
	}
	head, tail := max/2, len(s)-max/2
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	for tail < len(s) && !utf8.RuneStart(s[tail]) {
		tail++
	}
	return s[:head] + s[tail:], tail - head
}

func sessionFile(workspace, session string) string {
	return filepath.Join(SessionDir(workspace, session), "session.json")
}

func eventsFile(workspace, session string) string {
	return filepath.Join(SessionDir(workspace, session), "events.jsonl")
}

var workspaceNameRE = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// Create writes a new workspace. It fails if one of that name exists.
func Create(p entities.Workspace) error {
	if !workspaceNameRE.MatchString(p.Name) {
		return fmt.Errorf("workspace name %q must be letters, digits and dashes", p.Name)
	}
	if _, err := os.Stat(workspaceFile(p.Name)); err == nil {
		return fmt.Errorf("workspace %q already exists", p.Name)
	}
	if err := os.MkdirAll(filepath.Join(Dir(p.Name), "sessions"), 0o755); err != nil {
		return err
	}
	return writeJSON(workspaceFile(p.Name), p, 0o644)
}

// Save writes an existing workspace.
func Save(p entities.Workspace) error {
	return writeJSON(workspaceFile(p.Name), p, 0o644)
}

// Rename moves a workspace's data to a new name. The folder's name is the
// one that counts, so a crash after the move leaves nothing half done.
func Rename(p entities.Workspace, name string) (entities.Workspace, error) {
	if err := os.Rename(Dir(p.Name), Dir(name)); err != nil {
		return p, err
	}
	p.Name = name
	return p, Save(p)
}

// List returns every workspace, oldest first. A damaged workspace is skipped so
// one bad folder does not hide the rest.
func List() ([]entities.Workspace, error) {
	entries, err := os.ReadDir(Root())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []entities.Workspace
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var p entities.Workspace
		if err := readJSON(workspaceFile(e.Name()), &p); err != nil {
			continue
		}
		p.Name = e.Name()
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// Sessions loads every session of a workspace.
func Sessions(workspace string) ([]*entities.Session, error) {
	entries, err := os.ReadDir(filepath.Join(Dir(workspace), "sessions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*entities.Session
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t := new(entities.Session)
		if err := readJSON(sessionFile(workspace, e.Name()), t); err != nil {
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// SaveSession writes a session. 0600 because the file holds the session's MCP
// token.
func SaveSession(workspace string, t *entities.Session) error {
	if err := os.MkdirAll(SessionDir(workspace, t.Name), 0o755); err != nil {
		return err
	}
	t.UpdatedAt = time.Now().UTC()
	return SaveSessionSnapshot(workspace, t)
}

// SaveSessionSnapshot keeps a side update from changing the last-used time.
func SaveSessionSnapshot(workspace string, t *entities.Session) error {
	return writeJSON(sessionFile(workspace, t.Name), t, 0o600)
}

// DeleteSession removes a session's folder: its state and transcript.
func DeleteSession(workspace, session string) error {
	return os.RemoveAll(SessionDir(workspace, session))
}

// AppendEvent adds an event and returns its position after the newline.
// The server serializes writes to a transcript.
func AppendEvent(workspace, session string, e protocol.Event) (int64, error) {
	e.Offset = 0
	data, err := json.Marshal(e)
	if err != nil {
		return 0, err
	}
	return appendLine(eventsFile(workspace, session), data)
}

// appendLine adds a line to a file and returns the position after it. A last
// line that a crash or a full disk cut short is ended first, else the new
// line would join it and be lost with it.
func appendLine(path string, data []byte) (int64, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	line := append(data, '\n')
	if end > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], end-1); err != nil {
			return 0, err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(line); err != nil {
		return 0, err
	}
	return f.Seek(0, io.SeekEnd)
}

func journalFile(workspace string) string { return filepath.Join(Dir(workspace), "journal.jsonl") }

// AppendJournal adds one entry to the workspace's journal.
func AppendJournal(workspace string, e protocol.JournalEntry) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = appendLine(journalFile(workspace), data)
	return err
}

// Journal reads the workspace's journal, oldest first. A truncated last
// line, left by a crash mid-write, is skipped.
func Journal(workspace string) ([]protocol.JournalEntry, error) {
	return readEntries(journalFile(workspace))
}

func readEntries(path string) ([]protocol.JournalEntry, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []protocol.JournalEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		var e protocol.JournalEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

// SaveJournal writes the whole journal, as rotation leaves it.
func SaveJournal(workspace string, entries []protocol.JournalEntry) error {
	var b []byte
	for _, e := range entries {
		data, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b = append(append(b, data...), '\n')
	}
	return writeFile(journalFile(workspace), b, 0o644)
}

func costFile(workspace string) string { return filepath.Join(Dir(workspace), "costs.jsonl") }

// AppendCost adds a paid turn to the workspace's cost log.
func AppendCost(workspace string, c protocol.TurnCost) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = appendLine(costFile(workspace), data)
	return err
}

// Costs reads the workspace's cost log, oldest first.
func Costs(workspace string) ([]protocol.TurnCost, error) {
	f, err := os.Open(costFile(workspace))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []protocol.TurnCost
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var c protocol.TurnCost
		if json.Unmarshal(sc.Bytes(), &c) == nil {
			out = append(out, c)
		}
	}
	return out, sc.Err()
}

const maxEventLine = 16 * 1024 * 1024

// Events reads the last n events of a transcript; n <= 0 reads all. A
// truncated last line, left by a crash mid-write, is skipped.
func Events(workspace, session string, n int) ([]protocol.Event, error) {
	f, err := os.Open(eventsFile(workspace, session))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if n > 0 {
		return eventTail(f, n)
	}
	var out []protocol.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxEventLine)
	for sc.Scan() {
		var e protocol.Event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// NewID returns a random UUID v4, the form Claude requires for --session-id.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// NewToken returns a random secret for MCP authentication.
func NewToken() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v any, mode os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'), mode)
}

// writeFile replaces a file in one step, so a crash never leaves half of it.
func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
