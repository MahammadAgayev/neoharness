package server

import (
	"os"
	"path/filepath"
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
	if name != "my-api" {
		t.Errorf("name = %q, want my-api", name)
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
	if got := openFolder(t, h, other); got != "my-api-2" {
		t.Errorf("another folder of that name opened %q, want my-api-2", got)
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
	dir := mkdir(t, t.TempDir(), "api")
	// Its data is still on disk, though the server does not load it.
	if err := os.MkdirAll(store.Dir("api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := openFolder(t, h, dir); got != "api-2" {
		t.Errorf("opened %q, want api-2", got)
	}
}

// TestTheConfigNamesTheFirstSession: a new project's session has the name of
// first_session, and a project that has sessions keeps them.
func TestTheConfigNamesTheFirstSession(t *testing.T) {
	h := newServer(t, &fake{})
	root := t.TempDir()
	was := openFolder(t, h, mkdir(t, root, "was"))
	cfg := h.cfg
	cfg.FirstSession = "chat"
	h.SetSettings(cfg)
	for name, want := range map[string]string{openFolder(t, h, mkdir(t, root, "now")): "chat", was: firstSession} {
		if got := openFolder(t, h, filepath.Join(root, name)); got != name {
			t.Fatalf("%s opened %q", name, got)
		}
		if vs, _ := h.Sessions(name); len(vs) != 1 || vs[0].Name != want {
			t.Errorf("%s has sessions %+v, want %s", name, vs, want)
		}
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
