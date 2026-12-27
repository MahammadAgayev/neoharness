package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
)

func TestEventsTailAcrossChunks(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	dir := SessionDir("demo", "main")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 150*1024)
	data := []byte("{\"kind\":\"text\",\"text\":\"older\"}\n")
	data = append(data, []byte("{\"kind\":\"text\",\"text\":\""+long+"\"}\n")...)
	data = append(data, []byte("invalid\n{\"kind\":\"text\",\"text\":\"newest\"}\n{\"kind\":")...)
	if err := os.WriteFile(eventsFile("demo", "main"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	events, err := Events("demo", "main", 2)
	if err != nil || len(events) != 2 || events[0].Text != long || events[1].Text != "newest" {
		t.Fatalf("bad transcript tail: %d events, %v", len(events), err)
	}
	want := int64(bytes.LastIndexByte(data, '\n') + 1)
	if events[1].Offset != want {
		t.Fatalf("last event offset = %d, want %d", events[1].Offset, want)
	}
}

func TestCreateListSessionsEvents(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())

	if err := Create(entities.Workspace{Name: "demo", Pin: "/tmp/x", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := Create(entities.Workspace{Name: "demo"}); err == nil {
		t.Fatal("second create of the same name should fail")
	}
	if err := Create(entities.Workspace{Name: "Bad Name"}); err == nil {
		t.Fatal("invalid name should fail")
	}
	ps, err := List()
	if err != nil || len(ps) != 1 || ps[0].Pin != "/tmp/x" {
		t.Fatalf("List = %+v, %v", ps, err)
	}

	th := &entities.Session{Name: "api-tests", Token: "secret", CreatedAt: time.Now()}
	if err := SaveSession("demo", th); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(SessionDir("demo", "api-tests"), "session.json"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("session.json must be 0600 (holds a token): %v %v", info.Mode(), err)
	}
	ths, err := Sessions("demo")
	if err != nil || len(ths) != 1 || ths[0].Token != "secret" {
		t.Fatalf("Sessions = %+v, %v", ths, err)
	}

	var offset int64
	for i := range 5 {
		offset, err = AppendEvent("demo", "api-tests", protocol.Event{Kind: protocol.EventText, Text: string(rune('a' + i))})
		if err != nil {
			t.Fatal(err)
		}
	}
	// A crash mid-write leaves a torn last line; reading must survive it.
	f, _ := os.OpenFile(eventsFile("demo", "api-tests"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"kind":"te`)
	f.Close()

	evs, err := Events("demo", "api-tests", 2)
	if err != nil || len(evs) != 2 || evs[0].Text != "d" || evs[1].Text != "e" || evs[1].Offset != offset {
		t.Fatalf("Events tail = %+v, %v", evs, err)
	}
}

func TestNewIDIsUUIDv4(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if id := NewID(); !re.MatchString(id) {
		t.Fatalf("NewID = %q", id)
	}
}

func TestMigrateFromProjects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	old := filepath.Join(home, "projects")
	if err := os.MkdirAll(filepath.Join(old, "demo", "threads", "coordinator"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(old, "demo", "project.json"), []byte(`{"name":"demo","pin":"/src/demo"}`), 0o644)
	os.WriteFile(filepath.Join(old, "demo", "threads", "coordinator", "thread.json"), []byte(`{"name":"coordinator"}`), 0o600)

	if err := Migrate(); err != nil {
		t.Fatal(err)
	}
	ws, err := List()
	if err != nil || len(ws) != 1 || ws[0].Pin != "/src/demo" {
		t.Fatalf("List = %+v, %v", ws, err)
	}
	if ths, _ := Sessions("demo"); len(ths) != 1 {
		t.Fatalf("sessions = %+v", ths)
	}
	// The old path still reaches the data, for sessions that ran inside it.
	if _, err := os.Stat(filepath.Join(old, "demo", "workspace.json")); err != nil {
		t.Fatalf("old path: %v", err)
	}
	if err := Migrate(); err != nil {
		t.Fatalf("second run: %v", err)
	}
}

func TestMigrateFromThreads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	dir := Dir("demo")
	write := func(rel, data string) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("workspace.json", `{"name":"demo","threads":"codex"}`)
	write("threads/api/thread.json", `{"name":"api","role":"thread","sessionId":"c-1"}`)
	write("threads/api/images/ab", "png")
	write("artifacts/plan.md", "# Plan")
	write("journal.jsonl", `{"seq":1,"thread":"api","kind":"turn"}`+"\nnot json\n")
	write("costs.jsonl", `{"thread":"api","cost":1.5}`+"\n")

	for range 2 {
		if err := Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	ws, _ := List()
	if len(ws) != 1 || ws[0].Sessions != "codex" {
		t.Errorf("workspace = %+v", ws)
	}
	ss, _ := Sessions("demo")
	if len(ss) != 1 || ss[0].Conversation != "c-1" {
		t.Fatalf("sessions = %+v", ss)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "artifacts", "plan.md")); err != nil || string(body) != "# Plan" {
		t.Errorf("saved Markdown = %q, %v", body, err)
	}
	if es, err := Journal("demo"); err != nil || len(es) != 1 || es[0].Session != "api" {
		t.Errorf("journal = %+v, %v", es, err)
	}
	if cs, err := Costs("demo"); err != nil || len(cs) != 1 || cs[0].Session != "api" {
		t.Errorf("costs = %+v, %v", cs, err)
	}
	if fi, err := os.Stat(filepath.Join(SessionDir("demo", "api"), "session.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("session.json must stay 0600 (holds a token): %v, %v", fi, err)
	}
	// Agents were given paths of images under the old folder.
	if _, err := os.Stat(filepath.Join(dir, "threads", "api", "images", "ab")); err != nil {
		t.Errorf("old path: %v", err)
	}
}

func TestImagesAreKeptByContent(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	data := []byte("\x89PNG\r\n\x1a\npicture")
	a, err := SaveImage("demo", "api", data)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := SaveImage("demo", "api", data)
	if a != b {
		t.Errorf("the same image got two names, %q and %q", a, b)
	}
	got, err := Image("demo", "api", a)
	if err != nil || string(got) != string(data) {
		t.Fatalf("Image = %q, %v", got, err)
	}
	if _, err := Image("demo", "api", "../../other/session.json"); err == nil {
		t.Error("a path as an image name should fail")
	}
}

func TestToolResultsAreKeptApart(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	r := protocol.ToolResult{ID: "toolu_01", Output: "ok\n", File: "a.md", Hunks: []protocol.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+a"}}}}
	if err := SaveTool("demo", "api", r); err != nil {
		t.Fatal(err)
	}
	got, err := Tool("demo", "api", "toolu_01")
	if err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("Tool = %+v, %v; want %+v", got, err, r)
	}
	// A transcript from before results were kept has no tools folder.
	if _, err := Tool("demo", "old", "toolu_01"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a result never kept: %v, want os.ErrNotExist", err)
	}
	// Any agent's ids are kept, and none can name a file outside tools/.
	for _, id := range []string{"call.1", "a:b", "../../x", strings.Repeat("x", 300)} {
		if err := SaveTool("demo", "api", protocol.ToolResult{ID: id, Output: id}); err != nil {
			t.Fatalf("SaveTool(%q): %v", id, err)
		}
		if got, err := Tool("demo", "api", id); err != nil || got.Output != id {
			t.Errorf("Tool(%q) = %q, %v", id, got.Output, err)
		}
	}
	if _, err := os.Stat(filepath.Join(Dir("demo"), "x.json")); err == nil {
		t.Error("a path in an id wrote outside the tools folder")
	}
}

func TestALongToolOutputKeepsItsStartAndEnd(t *testing.T) {
	t.Setenv("NEOHARNESS_HOME", t.TempDir())
	out := "START" + strings.Repeat("é", MaxToolOutput) + "END"
	if err := SaveTool("demo", "api", protocol.ToolResult{ID: "t1", Output: out}); err != nil {
		t.Fatal(err)
	}
	got, _ := Tool("demo", "api", "t1")
	if !strings.HasPrefix(got.Output, "START") || !strings.HasSuffix(got.Output, "END") {
		t.Errorf("output starts %q and ends %q, want the start and end kept", got.Output[:5], got.Output[len(got.Output)-3:])
	}
	if len(got.Output) > MaxToolOutput || got.Cut != len(out)-len(got.Output) || !utf8.ValidString(got.Output) {
		t.Errorf("kept %d bytes, cut %d of %d, valid %v", len(got.Output), got.Cut, len(out), utf8.ValidString(got.Output))
	}
}
