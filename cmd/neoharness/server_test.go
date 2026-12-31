package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/serverapi"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// TestMain lets the test binary stand in for neoharness: spawnServer starts
// os.Executable, which here is this binary.
func TestMain(m *testing.M) {
	if os.Getenv("NEOHARNESS_TEST_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestBinaryVersionAsksTheBinaryOnDisk: a TUI opened before an update must
// compare the server with the binary it restarts it on, not with itself.
func TestBinaryVersionAsksTheBinaryOnDisk(t *testing.T) {
	dir := t.TempDir()
	write := func(name, out string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho "+out+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if v := binaryVersion(write("new", "new1111")); v != "new1111" {
		t.Fatalf("version = %q, want new1111", v)
	}
	if v := binaryVersion(write("dev", "unknown")); v != "" {
		t.Fatalf("version of a build without vcs data = %q, want empty", v)
	}
	if v := binaryVersion(filepath.Join(dir, "gone")); v != "" {
		t.Fatalf("version of a missing binary = %q, want empty", v)
	}
}

// TestServerRunsApartFromItsClients starts the server as the first neoharness does,
// checks that it is a process of its own that a second client shares, and
// stops it as `neoharness server stop` does.
func TestServerRunsApartFromItsClients(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	c, err := ensureServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.StopServer() })
	info, err := c.Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.PID == os.Getpid() || info.PID == 0 {
		t.Fatalf("server pid = %d, want a process of its own", info.PID)
	}
	again, err := ensureServer()
	if err != nil {
		t.Fatal(err)
	}
	if i, _ := again.Info(); i.PID != info.PID {
		t.Fatalf("a second client started another server: pid %d, then %d", info.PID, i.PID)
	}

	updates, err := c.Updates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := stopServer(c); err != nil {
		t.Fatal(err)
	}
	if c.Ping() == nil {
		t.Fatal("the server still answers after stop")
	}
	if _, err := os.Stat(serverapi.SocketPath()); !os.IsNotExist(err) {
		t.Fatalf("the socket is still there: %v", err)
	}
	last := protocol.Update{}
	for u := range updates {
		last = u
	}
	if last.Kind != protocol.UpdateStopped {
		t.Fatalf("last update = %q, want %q", last.Kind, protocol.UpdateStopped)
	}
	if err := stopServer(c); err == nil || err.Error() != "no server is running" {
		t.Fatalf("stop with no server = %v", err)
	}
}

func TestReloadKeepsTheServerAndRejectsInvalidLua(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	path := filepath.Join(home, "init.lua")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`neoharness.use("progress")`)
	stop, err := startServer(func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	c := serverapi.New(serverapi.SocketPath())
	info, err := c.Info()
	if err != nil {
		t.Fatal(err)
	}
	hasProgress := func() bool {
		t.Helper()
		actions, err := c.Actions()
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range actions {
			if action.Name == "progress" {
				return true
			}
		}
		return false
	}
	if !hasProgress() {
		t.Fatal("initial progress plugin is absent")
	}
	write(`neoharness.use(`)
	if err := c.Reload(); err == nil || !hasProgress() {
		t.Fatalf("invalid reload returned %v or lost the previous plugin", err)
	}
	write(`neoharness.plugins.clear()`)
	if err := c.Reload(); err != nil || hasProgress() {
		t.Fatalf("reload returned %v or left the disabled action", err)
	}
	if again, err := c.Info(); err != nil || again.Started != info.Started || again.PID != info.PID {
		t.Fatalf("reload restarted the server: %+v, %v", again, err)
	}
}

func TestEveryTUIGetsTheBindsAndAFailedReloadKeepsThem(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	path := filepath.Join(home, "init.lua")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`neoharness.bind("gQ", ":help<CR>")`)
	stop, err := startServer(func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	tuis := []*serverapi.Client{serverapi.New(serverapi.SocketPath()), serverapi.New(serverapi.SocketPath())}
	has := func(ui protocol.PluginUI, key string) bool {
		for _, b := range ui.Binds {
			if b.Key == key {
				return true
			}
		}
		return false
	}
	var updates []<-chan protocol.Update
	for _, c := range tuis {
		ui, err := c.Plugins()
		if err != nil || !has(ui, "gQ") || !has(ui, "<leader>s") || ui.Options["leader"] != " " {
			t.Fatalf("a TUI should get init.lua's and defaults.lua's binds and options: %+v, %v", ui, err)
		}
		ch, err := c.Updates(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		updates = append(updates, ch)
	}
	write(`neoharness.bind("gW", ":help<CR>")`)
	if err := tuis[0].Reload(); err != nil {
		t.Fatal(err)
	}
	for i, ch := range updates {
		for u := range ch {
			if u.Kind == protocol.UpdatePlugins {
				if !has(*u.Plugins, "gW") {
					t.Fatalf("TUI %d got the old binds after a reload", i)
				}
				break
			}
		}
	}
	write(`neoharness.bind(`)
	if err := tuis[1].Reload(); err == nil {
		t.Fatal("a reload of broken Lua should fail")
	}
	if ui, err := tuis[1].Plugins(); err != nil || !has(ui, "gW") || ui.Error != "" {
		t.Fatalf("a failed reload should keep the old binds: %+v, %v", ui, err)
	}
}

// TestASavedInitLuaTakesEffectByItself: the agent settings and the binds, with
// no :reload and no restart. A file with an error changes nothing but says so.
func TestASavedInitLuaTakesEffectByItself(t *testing.T) {
	defer func(d time.Duration) { watchEvery = d }(watchEvery)
	watchEvery = 20 * time.Millisecond
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	path := filepath.Join(home, "init.lua")
	write := func(path, src string) {
		t.Helper()
		// Rename it into place: on a slow machine the server can load the
		// empty file that WriteFile starts with.
		if err := os.WriteFile(path+".new", []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	stop, err := startServer(func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	c := serverapi.New(serverapi.SocketPath())
	if _, err := c.OpenFolder(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	wait := func(what, agent, key, failure string) {
		t.Helper()
		var ws []protocol.WorkspaceView
		var ui protocol.PluginUI
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			ws, _ = c.Workspaces()
			ui, _ = c.Plugins()
			if len(ws) == 1 && ws[0].Agent == agent && strings.Contains(ui.Error, failure) && (failure != "") == (ui.Error != "") &&
				slices.ContainsFunc(ui.Binds, func(b protocol.PluginBind) bool { return b.Key == key }) {
				return
			}
		}
		t.Fatalf("%s: agent %+v, error %q; want %s, %q and a bind on %s", what, ws, ui.Error, agent, failure, key)
	}
	wait("at start", "opencode", "<leader>s", "")
	write(path, `require("neoharness").setup({ agent = "claude" }) neoharness.bind("gQ", ":help<CR>")`)
	wait("a new init.lua", "claude", "gQ", "")
	write(path, `require("neoharness").setup({ agent = "opencode" }) neoharness.bind(`)
	wait("a syntax error", "claude", "gQ", "init.lua")
	write(path, `require("neoharness").setup({ agent = "nope" }) neoharness.bind("gW", ":help<CR>")`)
	wait("an agent that is not there", "claude", "gQ", `agent "nope"`)
	write(path, `neoharness.use("mine")`)
	wait("a plugin that is not there", "claude", "gQ", "mine")
	if err := os.MkdirAll(filepath.Join(home, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(home, "plugins", "mine.lua"), `require("neoharness").bind("gE", ":help<CR>")`)
	wait("the plugin is there now", "opencode", "gE", "")
}

func TestABrokenInitLuaAtStartLeavesTheDefaultBindsAndShowsTheError(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	t.Setenv("NEOHARNESS_LOG_LEVEL", "")
	if err := os.WriteFile(filepath.Join(home, "init.lua"), []byte("neoharness.bind(\"gQ\", \":help<CR>\")\nneoharness.bind(\"gW\")"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, err := startServer(func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	ui, err := serverapi.New(serverapi.SocketPath()).Plugins()
	if err != nil || !strings.Contains(ui.Error, "init.lua") || len(ui.Binds) < 10 || ui.Options["leader"] != " " {
		t.Fatalf("the TUI should get the default binds and the error: %+v, %v", ui, err)
	}
	if !slices.ContainsFunc(ui.Binds, func(b protocol.PluginBind) bool { return b.Key == "gQ" && b.From == protocol.BindInit }) {
		t.Fatalf("what init.lua bound before the error should stay: %+v", ui.Binds)
	}
	data, err := os.ReadFile(filepath.Join(home, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `level=ERROR msg="could not load Lua configuration"`) {
		t.Fatalf("the log should report the load error:\n%s", data)
	}
}

func TestServerLogLevels(t *testing.T) {
	const init = `
neoharness.plugins.clear()
neoharness.log("debug", "debug probe")
neoharness.log("info probe")
neoharness.log("warn", "warn probe")
neoharness.log("error", "error probe")
`
	tests := []struct {
		level string
		first int
	}{
		{"", 3},
		{"error", 3},
		{"warn", 2},
		{"info", 1},
		{"debug", 0},
		{"invalid", 3},
	}
	for _, tc := range tests {
		t.Run("level="+tc.level, func(t *testing.T) {
			home := shortHome(t)
			t.Setenv("NEOHARNESS_HOME", home)
			t.Setenv("NEOHARNESS_LOG_LEVEL", tc.level)
			if err := os.WriteFile(filepath.Join(home, "init.lua"), []byte(init), 0o600); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			stop, err := startServer(func() {})
			if err != nil {
				t.Fatal(err)
			}
			c := serverapi.New(serverapi.SocketPath())
			ws, err := c.OpenFolder(dir)
			if err == nil {
				err = c.OpenSession(ws.Name, "demo", "")
			}
			stop()
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(home, "server.log"))
			if err != nil {
				t.Fatal(err)
			}
			log := string(data)
			for i, level := range []string{"DEBUG", "INFO", "WARN", "ERROR"} {
				probe := `level=` + level + ` msg="` + strings.ToLower(level) + ` probe"`
				if got, want := strings.Contains(log, probe), i >= tc.first; got != want {
					t.Errorf("log contains %q = %t, want %t:\n%s", probe, got, want, log)
				}
			}
			if got, want := strings.Contains(log, `level=INFO msg="server started"`), tc.first <= 1; got != want {
				t.Errorf("log contains server start = %t, want %t:\n%s", got, want, log)
			}
			if tc.level == "invalid" && !strings.Contains(log, "invalid NEOHARNESS_LOG_LEVEL") {
				t.Errorf("missing invalid-level error:\n%s", log)
			}
			state := "project=" + ws.Name + " session=demo state=idle"
			if got, want := strings.Contains(log, state), tc.level == "debug"; got != want {
				t.Errorf("log contains %q = %t, want %t:\n%s", state, got, want, log)
			}
		})
	}
}

// Two servers with homes of their own run side by side, and a second one on the
// same home is refused: both would write the same sessions.
func TestOneServerPerHome(t *testing.T) {
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	first, second := shortHome(t), shortHome(t)
	var clients []*serverapi.Client
	for _, home := range []string{first, second} {
		t.Setenv("NEOHARNESS_HOME", home)
		c, err := ensureServer()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stopServer(c) })
		clients = append(clients, c)
	}
	if _, err := startServer(func() {}); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Fatalf("a second server on the same home: err = %v", err)
	}
	for _, c := range clients {
		if err := c.Ping(); err != nil {
			t.Fatal(err)
		}
	}
}

// Many neoharness started at once share one server, and a broken init.lua says
// why in one line and leaves the running server alone.
func TestServerStart(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	t.Setenv("NEOHARNESS_HOME", home)
	lua := filepath.Join(home, "init.lua")
	slow := "local t = os.clock() while os.clock() - t < 0.2 do end"
	if err := os.WriteFile(lua, []byte(slow), 0o644); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error)
	for range 5 {
		go func() { _, err := ensureServer(); errs <- err }()
	}
	for range 5 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	c := serverapi.New(serverapi.SocketPath())
	t.Cleanup(func() { _ = stopServer(c) })
	before, err := c.Info()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lua, []byte("local x = nil; x.y = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := restartServer(c); err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "init.lua") {
		t.Fatalf("err = %v, want one line that names init.lua", err)
	}
	if after, err := c.Info(); err != nil || after.PID != before.PID {
		t.Fatalf("the running server went: %+v, %v", after, err)
	}
}

// shortHome is a home whose socket path fits the 104 bytes macOS allows,
// which a test's own TempDir, named after the test, may not.
func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "nh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestServerDoesNotReplaceAListeningSocket(t *testing.T) {
	home := shortHome(t)
	t.Setenv("NEOHARNESS_HOME", home)
	socket := filepath.Join(home, "server.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("[]")) })}
	defer srv.Close()
	go srv.Serve(ln)
	if stop, err := startServer(func() {}); err == nil || !strings.Contains(err.Error(), "another server") {
		if stop != nil {
			stop()
		}
		t.Fatalf("beside a listening server: err = %v", err)
	}
	c := serverapi.Find()
	if err := c.Ping(); err != nil || c.Socket() != socket {
		t.Fatalf("client socket %q, ping error %v", c.Socket(), err)
	}
}
