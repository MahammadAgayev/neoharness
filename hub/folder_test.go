package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/hub/agent"
	"github.com/MahammadAgayev/neoharness/hub/workspace"
)

func openFolder(t *testing.T, h *Hub, dir string) string {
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
	vs, _ := h.Threads(name)
	if len(vs) != 1 || vs[0].Name != firstThread || vs[0].Role != model.RoleThread {
		t.Errorf("a new project has %+v, want one plain session", vs)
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
	if err := h.OpenThread("old", model.User, "fix", ""); err != nil {
		t.Fatal(err)
	}
	if got := openFolder(t, h, dir); got != "old" {
		t.Fatalf("opened %q, want old", got)
	}
	if vs, _ := h.Threads("old"); len(vs) != 2 {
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
	if err := h.OpenThread("one", model.User, "fix", "go"); err != nil {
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
	// Its data is still on disk, though the hub does not load it.
	if err := os.MkdirAll(workspace.Dir("api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := openFolder(t, h, dir); got != "api-2" {
		t.Errorf("opened %q, want api-2", got)
	}
}

func TestADocStartedWithNoCoordinatorGoesToTheLastSession(t *testing.T) {
	h := newHub(t, &fake{})
	name := openFolder(t, h, t.TempDir())
	if err := h.OpenThread(name, model.User, "fix", "go"); err != nil {
		t.Fatal(err)
	}
	stateIs(t, h, name, "fix", model.StateIdle)
	a, _, err := h.EditArtifact(name, "plan", "# Plan\n", "", 0, false)
	if err != nil || a.Thread != "fix" {
		t.Errorf("held by %q, %v; want fix", a.Thread, err)
	}
}

// A coordinator is a session you can delete; the next one starts afresh, and
// the threads hear of a coordinator only while there is one.
func TestTheCoordinatorComesAndGoes(t *testing.T) {
	f := &fake{}
	h := newHub(t, f)
	name := openFolder(t, h, t.TempDir())
	prompt := func(text string) string {
		n := len(f.requests())
		_ = h.Send(name, model.User, firstThread, text)
		eventually(t, "the turn", func() bool { return len(f.requests()) > n })
		stateIs(t, h, name, firstThread, model.StateIdle)
		return f.requests()[n].SystemPrompt
	}
	if p := prompt("one"); strings.Contains(p, "coordinator") {
		t.Fatalf("no coordinator, but the prompt names it: %s", p)
	}
	for range 2 {
		if err := h.OpenCoordinator(name); err != nil {
			t.Fatal(err)
		}
	}
	if vs, _ := h.Threads(name); len(vs) != 2 {
		t.Fatalf("%d sessions, want the first and one coordinator", len(vs))
	}
	if p := prompt("two"); !strings.Contains(p, "coordinator") {
		t.Fatal("the prompt must name the coordinator")
	}
	if err := h.Delete(name, model.Coordinator); err != nil {
		t.Fatal(err)
	}
	if p := prompt("three"); strings.Contains(p, "coordinator") {
		t.Fatal("the coordinator is gone, but the prompt names it")
	}
	if err := h.OpenCoordinator(name); err != nil {
		t.Fatal(err)
	}
}

// A session an older neoharness ran over ssh keeps its place and runs no
// more: its folder is not one of this machine.
func TestAnOldSSHSessionDoesNotRunHere(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	h0.Close()
	old := &workspace.Thread{Name: "far", Role: model.RoleThread, Location: model.Location{Host: "gpu1", Dir: t.TempDir()},
		Queue: []workspace.Message{{From: model.User, Text: "go"}}}
	if err := workspace.SaveThread("demo", old); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Thread) agent.Agent { return f }})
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
	ts, _ := workspace.Threads("demo")
	for _, th := range ts {
		if th.Name == "far" && th.Location.Host != "gpu1" {
			t.Fatal("the host is lost from disk")
		}
	}
}

// What a deleted session waited for does not come back on a new one that
// takes its name; and a long entry does not hide the ones after it.
func TestADeletedSessionsQuestionStaysGone(t *testing.T) {
	h0 := newHub(t, &fake{})
	pinned(t, h0, "demo")
	_ = h0.OpenThread("demo", model.User, "main", "")
	_ = h0.OpenThread("demo", model.User, "other", "")
	_ = h0.Ask("demo", "main", "Old question?", nil)
	if err := h0.Delete("demo", "main"); err != nil {
		t.Fatal(err)
	}
	_ = h0.OpenThread("demo", model.User, "main", "")
	_ = h0.OpenThread("demo", model.User, "long", "")
	_ = h0.Ask("demo", "long", strings.Repeat("x", 70_000), nil)
	_ = h0.Ask("demo", "other", "Which one?", nil)
	h0.Close()
	h, err := New(Config{Factory: func(string, workspace.Workspace, workspace.Thread) agent.Agent { return &fake{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var got []string
	for _, w := range h.Waits() {
		got = append(got, w.Thread)
	}
	if strings.Join(got, " ") != "long other" {
		t.Fatalf("waits on %q, want long and other", got)
	}
}
