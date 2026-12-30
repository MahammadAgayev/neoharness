package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
)

func openFolder(t *testing.T, h *Server, dir string) string {
	t.Helper()
	v, err := h.OpenFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	return v.Name
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpenFolderIsOneProjectPerFolder(t *testing.T) {
	h := newServer(t, &fake{})
	root := t.TempDir()
	api, other := mkdir(t, root, "a", "My_API"), mkdir(t, root, "b", "My_API")
	name := openFolder(t, h, api)
	real, err := filepath.EvalSymlinks(api)
	if err != nil {
		t.Fatal(err)
	}
	if name != folderID(real) || !strings.HasSuffix(name, "-a-My-API") {
		t.Errorf("name = %q, want the path of %s", name, real)
	}
	if again := openFolder(t, h, api); again != name {
		t.Errorf("the same folder opened %q, then %q", name, again)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(api, link); err != nil {
		t.Skip(err)
	}
	if got := openFolder(t, h, link); got != name {
		t.Errorf("a symlink opened %q, want %q", got, name)
	}
	if got := openFolder(t, h, other); got == name || !strings.HasSuffix(got, "-b-My-API") {
		t.Errorf("another folder of that name opened %q, want its own path", got)
	}
	vs, _ := h.Sessions(name)
	if len(vs) != 1 || vs[0].Name != firstSession {
		t.Errorf("a new project has %+v, want one session", vs)
	}
	if _, err := h.OpenFolder(filepath.Join(root, "gone")); err == nil {
		t.Error("a folder that is not there should be refused")
	}
}

func TestOpenFolderFindsAnOldWorkspace(t *testing.T) {
	h := newServer(t, &fake{})
	dir := t.TempDir()
	if err := h.CreateWorkspace("old", dir); err != nil {
		t.Fatal(err)
	}
	if err := h.OpenSession("old", protocol.User, "fix", ""); err != nil {
		t.Fatal(err)
	}
	if got := openFolder(t, h, dir); got != "old" {
		t.Fatalf("opened %q, want old", got)
	}
	if vs, _ := h.Sessions("old"); len(vs) != 2 {
		t.Errorf("sessions = %+v, want the two it had", vs)
	}
}

func TestOpenFolderOfTwoTakesTheOneUsedLast(t *testing.T) {
	h := newServer(t, &fake{})
	dir := t.TempDir()
	for _, n := range []string{"one", "two"} {
		if err := h.CreateWorkspace(n, dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.OpenSession("one", protocol.User, "fix", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "one", "fix", protocol.StateIdle)
	if got := openFolder(t, h, dir); got != "one" {
		t.Errorf("opened %q, want one", got)
	}
}

func TestOpenFolderSkipsADeletedWorkspacesName(t *testing.T) {
	h := newServer(t, &fake{})
	dir, err := filepath.EvalSymlinks(mkdir(t, t.TempDir(), "api"))
	if err != nil {
		t.Fatal(err)
	}
	// Its data is still on disk, though the server does not load it.
	if err := os.MkdirAll(store.Dir(folderID(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := openFolder(t, h, dir), folderID(dir)+"-2"; got != want {
		t.Errorf("opened %q, want %s", got, want)
	}
}

// TestTheConfigNamesTheFirstSession: a new project's session has the name of
// first_session, and a project that has sessions keeps them.
func TestTheConfigNamesTheFirstSession(t *testing.T) {
	h := newServer(t, &fake{})
	root := t.TempDir()
	openFolder(t, h, mkdir(t, root, "was"))
	cfg := h.cfg
	cfg.FirstSession = "chat"
	h.SetSettings(cfg)
	mkdir(t, root, "now")
	for folder, want := range map[string]string{"now": "chat", "was": firstSession} {
		name := openFolder(t, h, filepath.Join(root, folder))
		if vs, _ := h.Sessions(name); len(vs) != 1 || vs[0].Name != want {
			t.Errorf("%s has sessions %+v, want %s", name, vs, want)
		}
	}
}

func TestFolderIDIsThePathAsClaudeCodeWritesIt(t *testing.T) {
	for dir, want := range map[string]string{
		"/src/EcoSteaMobile":      "-src-EcoSteaMobile",
		"/src/my_api.v2":          "-src-my-api-v2",
		`C:\src\api`:              "C--src-api",
		strings.Repeat("/a", 200): strings.Repeat("-a", maxID/2),
	} {
		if got := folderID(dir); got != want {
			t.Errorf("folderID(%q) = %q, want %q", dir, got, want)
		}
	}
}

// Two paths can have one id: the second gets a number, and both keep their
// names when the server starts again.
func TestTwoPathsOfOneIDAreTwoProjects(t *testing.T) {
	h := newServer(t, &fake{})
	root := t.TempDir()
	dirs := []string{mkdir(t, root, "b-c"), mkdir(t, root, "b", "c")}
	one, two := openFolder(t, h, dirs[0]), openFolder(t, h, dirs[1])
	if two != one+"-2" {
		t.Fatalf("opened %q and %q, want a number on the second", one, two)
	}
	h.Close()
	h, err := New(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if a, b := openFolder(t, h, dirs[0]), openFolder(t, h, dirs[1]); a != one || b != two {
		t.Errorf("after a restart opened %q and %q, want %q and %q", a, b, one, two)
	}
}

func TestLabelsTellFoldersOfOneNameApart(t *testing.T) {
	h := newServer(t, &fake{})
	root := t.TempDir()
	label := func(dir string) string {
		t.Helper()
		v, err := h.OpenFolder(dir)
		if err != nil {
			t.Fatal(err)
		}
		return v.Label
	}
	work := mkdir(t, root, "work", "api")
	if got := label(work); got != "api" {
		t.Errorf("alone, the label is %q, want api", got)
	}
	updates, stop := h.Subscribe()
	defer stop()
	if got := label(mkdir(t, root, "private", "api")); got != "private/api" {
		t.Errorf("the second is %q, want private/api", got)
	}
	// An open TUI of the first hears its new label.
	id := openFolder(t, h, work)
	heard := ""
	for len(updates) > 0 {
		if u := <-updates; u.Summary != nil && u.Workspace == id {
			heard = u.Summary.Label
		}
	}
	if heard != "work/api" {
		t.Errorf("the first heard the label %q, want work/api", heard)
	}
}

// A project from before names were paths moves to its path's name at the
// next start, with its sessions, transcript and token.
func TestAnOldProjectMovesToItsPathsName(t *testing.T) {
	h := newServer(t, &fake{})
	dir := mkdir(t, t.TempDir(), "My_API")
	if err := h.CreateWorkspace("my-api", dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Send("my-api", protocol.User, firstSession, "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "my-api", firstSession, protocol.StateIdle)
	before, _ := store.Events("my-api", firstSession, 0)
	h.Close()
	h, err := New(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	name := folderID(dir)
	after, _ := store.Events(name, firstSession, 0)
	if len(before) == 0 || len(after) != len(before) {
		t.Errorf("%d events before, %d after", len(before), len(after))
	}
	if _, err := os.Stat(store.Dir("my-api")); !os.IsNotExist(err) {
		t.Errorf("the old folder is still there: %v", err)
	}
	if ps, _ := store.List(); len(ps) != 1 || ps[0].Name != name {
		t.Errorf("on disk = %+v, want %s", ps, name)
	}
	if v := view(t, h, name, firstSession); v.Workspace != name {
		t.Errorf("the session is of %q", v.Workspace)
	}
}
