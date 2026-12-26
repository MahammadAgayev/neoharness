package main

// The import rules that keep the server and TUI tests fast: they run in seconds
// without a model or a terminal. They are easy to break by accident, one
// convenient import is all it takes, so they live here as failing tests.
//
// The modules carry the large rules: api, server and tui are Go modules of
// their own, and a module builds only against the modules its go.mod
// requires. The tests below keep those go.mod files honest and check the
// rules inside a module.

import (
	"go/build"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const repo = "github.com/MahammadAgayev/neoharness"

// repoRoot locates the repository from this file's own path, so the test
// does not depend on the working directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate this test file")
	}
	// .../cmd/neoharness/architecture_test.go -> repository root
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// imports returns the non-test imports of one package.
func imports(t *testing.T, pkg string) []string {
	t.Helper()
	p, err := build.ImportDir(filepath.Join(repoRoot(t), pkg), 0)
	if err != nil {
		t.Fatalf("reading %s: %v", pkg, err)
	}
	return p.Imports
}

// TestModulesRequireOnlyTheAPI: the TUI talks to the server only through the
// API, and the server knows no TUI. go.work would build an import that a go.mod
// does not require, so the go.mod files are what this checks.
func TestModulesRequireOnlyTheAPI(t *testing.T) {
	forbidden := map[string][]string{
		"api":    {repo + "/server", repo + "/tui"},
		"server": {repo + "/tui"},
		"tui":    {repo + "/server"},
	}
	for mod, bad := range forbidden {
		b, err := os.ReadFile(filepath.Join(repoRoot(t), mod, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			for _, f := range bad {
				if strings.Contains(line, f+" ") || strings.Contains(line, f+"\t") || strings.HasSuffix(line, f) {
					t.Errorf("%s/go.mod names %s: %s", mod, f, strings.TrimSpace(line))
				}
			}
		}
	}
}

// TestAgentInterfaceKnowsNoAdapters keeps the boundary a boundary. If the
// interface package imported an adapter, the adapters could not import it.
func TestAgentInterfaceKnowsNoAdapters(t *testing.T) {
	for _, imp := range imports(t, "server/agent") {
		if strings.HasPrefix(imp, repo+"/") {
			t.Errorf("server/agent should depend on nothing of ours, imports %s", imp)
		}
	}
}

// TestPromptsDependsOnlyOnItself keeps prompt text free of server state, so
// what an agent is told can be checked without a server.
func TestPromptsDependsOnlyOnItself(t *testing.T) {
	for _, imp := range imports(t, "server/prompts") {
		if strings.HasPrefix(imp, repo+"/") {
			t.Errorf("server/prompts imports %s — prompts should take plain inputs", imp)
		}
	}
}

// TestServerKnowsNoTransport keeps the server testable with a fake agent: it must
// not know which CLI runs a turn, how MCP or the local API are served.
func TestServerKnowsNoTransport(t *testing.T) {
	forbidden := []string{
		repo + "/server/agent/claude",
		repo + "/server/agent/opencode",
		repo + "/server/mcpserver",
		repo + "/server/apiserver",
		"github.com/modelcontextprotocol/go-sdk",
	}
	for _, imp := range imports(t, "server") {
		for _, bad := range forbidden {
			if imp == bad || strings.HasPrefix(imp, bad+"/") {
				t.Errorf("server imports %s", imp)
			}
		}
	}
}

// TestDataPackagesStayLeaves: model and linediff depend on nothing of ours,
// and workspace and serverapi only on model.
func TestDataPackagesStayLeaves(t *testing.T) {
	for _, pkg := range []string{"api/model", "api/linediff"} {
		for _, imp := range imports(t, pkg) {
			if strings.HasPrefix(imp, repo+"/") {
				t.Errorf("%s should be a leaf but imports %s", pkg, imp)
			}
		}
	}
	for _, pkg := range []string{"server/workspace", "api/serverapi"} {
		for _, imp := range imports(t, pkg) {
			if strings.HasPrefix(imp, repo+"/") && imp != repo+"/api/model" {
				t.Errorf("%s may import only model, imports %s", pkg, imp)
			}
		}
	}
}
