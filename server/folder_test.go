package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/workspace"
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
	h := newHub(t, &fake{})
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
	h := newHub(t, &fake{})
	dir := t.TempDir()
	if err := h.CreateWorkspace("old", dir); err != nil {
		t.Fatal(err)
	}
	if err := h.OpenSession("old", model.User, "fix", ""); err != nil {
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
	h := newHub(t, &fake{})
	dir := t.TempDir()
	for _, n := range []string{"one", "two"} {
		if err := h.CreateWorkspace(n, dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.OpenSession("one", model.User, "fix", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "one", "fix", model.StateIdle)
	if got := openFolder(t, h, dir); got != "one" {
		t.Errorf("opened %q, want one", got)
	}
}

func TestOpenFolderSkipsADeletedWorkspacesName(t *testing.T) {
	h := newHub(t, &fake{})
	dir := mkdir(t, t.TempDir(), "api")
	// Its data is still on disk, though the server does not load it.
	if err := os.MkdirAll(workspace.Dir("api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := openFolder(t, h, dir); got != "api-2" {
		t.Errorf("opened %q, want api-2", got)
	}
}

func TestADocThePersonStartsGoesToTheLastSession(t *testing.T) {
	h := newHub(t, &fake{})
	name := openFolder(t, h, t.TempDir())
	if err := h.OpenSession(name, model.User, "fix", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, name, "fix", model.StateIdle)
	a, _, err := h.EditArtifact(name, "plan", "# Plan\n", "", 0, false)
	if err != nil || a.Session != "fix" {
		t.Errorf("held by %q, %v; want fix", a.Session, err)
	}
}

// A coordinator of an older neoharness is a session like the others: it goes
// on with its conversation and its queue, and a session can write to it.
func TestAnOldCoordinatorIsASession(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	dir := h0.workspaces["demo"].p.Pin
	h0.Close()
	write := func(path, text string) {
		if err := os.WriteFile(filepath.Join(workspace.Dir("demo"), path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(t, workspace.Dir("demo"), "sessions", "coordinator")
	write("workspace.json", fmt.Sprintf(`{"name":"demo","pin":%q,"coordinator":"claude","reopenCompact":"ask","boardSeq":7}`, dir))
	write("sessions/coordinator/session.json", fmt.Sprintf(`{"name":"coordinator","role":"coordinator","location":{"dir":%q},
		"conversation":"c-1","started":true,"token":"t-1","queue":[{"from":"user","text":"split the work"}]}`, dir))
	f := &fake{}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	eventually(t, "the queued message", func() bool { return len(f.requests()) == 1 })
	stateIs(t, h, "demo", "coordinator", model.StateIdle)
	r := f.requests()[0]
	if !r.Resume || r.Conversation != "c-1" || r.Prompt != "split the work" || !strings.HasPrefix(r.SystemPrompt, `You are the session "coordinator"`) {
		t.Fatalf("request = %+v", r)
	}
	if err := h.Send("demo", firstSession, "coordinator", "done"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, "demo", "coordinator", model.StateIdle)
	if err := h.Resolve("demo", model.User, "coordinator"); err != nil {
		t.Fatal(err)
	}
}

// A session an older neoharness ran over ssh keeps its place and runs no
// more: its folder is not one of this machine.
func TestAnOldSSHSessionDoesNotRunHere(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &workspace.Session{Name: "far", Location: model.Location{Host: "gpu1", Dir: t.TempDir()},
		Queue: []workspace.Message{{From: model.User, Text: "go"}}}
	if err := workspace.SaveSession("demo", old); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Session) agent.Agent { return f }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Send("demo", model.User, "far", "again"); err == nil || !strings.Contains(err.Error(), "gpu1") {
		t.Fatalf("err = %v, want one that names the host", err)
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("%d turns ran here", n)
	}
	ts, _ := workspace.Sessions("demo")
	for _, th := range ts {
		if th.Name == "far" && th.Location.Host != "gpu1" {
			t.Fatal("the host is lost from disk")
		}
	}
}
