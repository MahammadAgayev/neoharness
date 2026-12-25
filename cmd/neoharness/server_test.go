package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/api/hubapi"
	"github.com/MahammadAgayev/neoharness/api/model"
)

// TestMain lets the test binary stand in for neoharness: spawnHub starts
// os.Executable, which here is this binary.
func TestMain(m *testing.M) {
	if os.Getenv("NEOHARNESS_TEST_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestBinaryVersionAsksTheBinaryOnDisk: a TUI opened before an update must
// compare the hub with the binary it restarts it on, not with itself.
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

// TestHubRunsApartFromItsClients starts the hub as the first neoharness does,
// checks that it is a process of its own that a second client shares, and
// stops it as `neoharness hub stop` does.
func TestHubRunsApartFromItsClients(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_HOME", home)
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	c, err := ensureHub()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.StopHub() })
	info, err := c.Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.PID == os.Getpid() || info.PID == 0 {
		t.Fatalf("hub pid = %d, want a process of its own", info.PID)
	}
	again, err := ensureHub()
	if err != nil {
		t.Fatal(err)
	}
	if i, _ := again.Info(); i.PID != info.PID {
		t.Fatalf("a second client started another hub: pid %d, then %d", info.PID, i.PID)
	}

	updates, err := c.Updates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := stopHub(c); err != nil {
		t.Fatal(err)
	}
	if c.Ping() == nil {
		t.Fatal("the hub still answers after stop")
	}
	if _, err := os.Stat(hubapi.SocketPath()); !os.IsNotExist(err) {
		t.Fatalf("the socket is still there: %v", err)
	}
	last := model.Update{}
	for u := range updates {
		last = u
	}
	if last.Kind != model.UpdateStopped {
		t.Fatalf("last update = %q, want %q", last.Kind, model.UpdateStopped)
	}
	if err := stopHub(c); err == nil || err.Error() != "no hub is running" {
		t.Fatalf("stop with no hub = %v", err)
	}
}

// Two hubs with homes of their own run side by side, and a second one on the
// same home is refused: both would write the same sessions.
func TestOneHubPerHome(t *testing.T) {
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	first, second := t.TempDir(), t.TempDir()
	var clients []*hubapi.Client
	for _, home := range []string{first, second} {
		t.Setenv("NEOHARNESS_HOME", home)
		c, err := ensureHub()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stopHub(c) })
		clients = append(clients, c)
	}
	if _, err := startHub(func() {}); err == nil || !strings.Contains(err.Error(), "another hub") {
		t.Fatalf("a second hub on the same home: err = %v", err)
	}
	for _, c := range clients {
		if err := c.Ping(); err != nil {
			t.Fatal(err)
		}
	}
}

// Many neoharness started at once share one hub, and a broken init.lua says
// why in one line and leaves the running hub alone.
func TestHubStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	t.Setenv("NEOHARNESS_HOME", home)
	lua := filepath.Join(home, "init.lua")
	slow := "local t = os.clock() while os.clock() - t < 0.2 do end"
	if err := os.WriteFile(lua, []byte(slow), 0o644); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error)
	for range 5 {
		go func() { _, err := ensureHub(); errs <- err }()
	}
	for range 5 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	c := hubapi.New(hubapi.SocketPath())
	t.Cleanup(func() { _ = stopHub(c) })
	before, err := c.Info()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lua, []byte("local x = nil; x.y = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := restartHub(c); err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "init.lua") {
		t.Fatalf("err = %v, want one line that names init.lua", err)
	}
	if after, err := c.Info(); err != nil || after.PID != before.PID {
		t.Fatalf("the running hub went: %+v, %v", after, err)
	}
}
