package main

// The import rules that keep the server and TUI tests fast: they run in seconds
// without a model or a terminal. They are easy to break by accident, one
// convenient import is all it takes, so they live here as failing tests.

import (
	"go/build"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	return filepath.Join(filepath.Dir(file), "..", "..")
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

// The app and the server communicate through shared packages. Those packages
// cannot depend on either side.
func TestServerAndAppStaySeparate(t *testing.T) {
	walkPackages(t, func(dir string, imports []string) {
		pkg, _, _ := strings.Cut(strings.TrimPrefix(dir, "internal/"), "/")
		if !strings.HasPrefix(dir, "internal/") {
			return
		}
		for _, imp := range imports {
			from, ok := strings.CutPrefix(imp, repo+"/")
			if !ok {
				continue
			}
			switch {
			case inPackage(from, "internal/server") && pkg != "server",
				inPackage(from, "internal/app") && pkg != "app":
				t.Errorf("%s must not import %s", dir, imp)
			}
		}
	})
}

// Each side is built in layers, and a lower layer that knows a higher one is
// not a layer. The app is styled text, then buffers, then the editor's windows
// and keys. The terminal, tui, stands beside them and draws only styled text.
// Plugins are Lua files, which the engine runs over the API.
func TestLayersKnowOnlyWhatIsBelow(t *testing.T) {
	above := map[string][]string{
		"internal/tui":         {"internal/app"},
		"internal/editor":      {"internal/app"},
		"internal/buffers":     {"internal/editor", "internal/app"},
		"internal/styled":      {"internal/buffers", "internal/editor", "internal/tui", "internal/app"},
		"internal/scripting":   {"internal/lua", "internal/server/apiserver", "cmd/neoharness"},
		"internal/lua":         {"cmd/neoharness"},
		"internal/lua/builtin": {"internal/lua"},
	}
	walkPackages(t, func(dir string, imports []string) {
		for _, imp := range imports {
			layer := strings.TrimPrefix(imp, repo+"/")
			users, ok := above[layer]
			if ok && !inPackage(dir, layer) && !slices.ContainsFunc(users, func(u string) bool { return inPackage(dir, u) }) {
				t.Errorf("%s must not import %s", dir, imp)
			}
		}
	})
}

// TestOnlyTwoPackagesKnowLua keeps scripting what the shell and a key can use
// too, and the windows and the terminal free of a script engine.
func TestOnlyTwoPackagesKnowLua(t *testing.T) {
	allowed := []string{"internal/lua", "internal/app/markdown"}
	walkPackages(t, func(dir string, imports []string) {
		for _, imp := range imports {
			if strings.HasPrefix(imp, "github.com/yuin/gopher-lua") && !slices.Contains(allowed, dir) {
				t.Errorf("%s imports %s; only %v may", dir, imp, allowed)
			}
		}
	})
}

func inPackage(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

// TestAgentInterfaceKnowsNoAdapters keeps the boundary a boundary. If the
// interface package imported an adapter, the adapters could not import it.
func TestAgentInterfaceKnowsNoAdapters(t *testing.T) {
	for _, imp := range imports(t, "internal/server/agent") {
		if strings.HasPrefix(imp, repo+"/") {
			t.Errorf("server/agent should depend on nothing of ours, imports %s", imp)
		}
	}
}

// TestPromptsDependsOnlyOnItself keeps prompt text free of server state, so
// what an agent is told can be checked without a server.
func TestPromptsDependsOnlyOnItself(t *testing.T) {
	for _, imp := range imports(t, "internal/server/prompts") {
		if strings.HasPrefix(imp, repo+"/") {
			t.Errorf("server/prompts imports %s — prompts should take plain inputs", imp)
		}
	}
}

// TestServerKnowsNoTransport keeps the server testable with a fake agent: it must
// not know which CLI runs a turn, how MCP or the local API are served.
func TestServerKnowsNoTransport(t *testing.T) {
	forbidden := []string{
		repo + "/internal/server/agent/claude",
		repo + "/internal/server/agent/opencode",
		repo + "/internal/server/mcpserver",
		repo + "/internal/server/apiserver",
		"github.com/modelcontextprotocol/go-sdk",
	}
	for _, imp := range imports(t, "internal/server") {
		for _, bad := range forbidden {
			if inPackage(imp, bad) {
				t.Errorf("server imports %s", imp)
			}
		}
	}
}

// TestOnlyTheBinaryKnowsTheAdapters keeps every agent CLI behind the agent
// interface: no package but cmd/neoharness imports an adapter, and an adapter
// imports only the interface and small shared helpers.
func TestOnlyTheBinaryKnowsTheAdapters(t *testing.T) {
	root := repoRoot(t)
	adapters := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(root, "internal/server/agent"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != "testdata" {
			adapters[repo+"/internal/server/agent/"+e.Name()] = true
		}
	}
	allowed := map[string]bool{
		repo + "/internal/server/agent":     true,
		repo + "/internal/server/agentproc": true,
		repo + "/internal/server/procgroup": true,
		repo + "/internal/shared/linediff":  true,
		repo + "/internal/shared/oneline":   true,
	}
	walkPackages(t, func(dir string, imports []string) {
		if dir == "cmd/neoharness" {
			return
		}
		self := repo + "/" + dir
		for _, imp := range imports {
			switch {
			case adapters[self] && strings.HasPrefix(imp, repo+"/") && !allowed[imp]:
				t.Errorf("adapter %s imports %s", dir, imp)
			case !adapters[self] && adapters[imp]:
				t.Errorf("%s imports the adapter %s; only cmd/neoharness may", dir, imp)
			}
		}
	})
}

func walkPackages(t *testing.T, visit func(string, []string)) {
	t.Helper()
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		p, err := build.ImportDir(path, 0)
		if _, noGo := err.(*build.NoGoError); noGo {
			return nil
		}
		if err != nil {
			return err
		}
		visit(filepath.ToSlash(rel), p.Imports)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestTheTerminalKnowsOnlyStyledText keeps tui a library for the terminal.
func TestTheTerminalKnowsOnlyStyledText(t *testing.T) {
	for _, imp := range imports(t, "internal/tui") {
		if strings.HasPrefix(imp, repo+"/") && imp != repo+"/internal/styled" {
			t.Errorf("internal/tui must not import %s", imp)
		}
	}
}

// TestTheEditorKnowsNoServer keeps windows and keys apart from the server and
// the terminal: what else they need, they ask of editor.Host.
func TestTheEditorKnowsNoServer(t *testing.T) {
	allowed := []string{repo + "/internal/buffers", repo + "/internal/styled"}
	for _, imp := range imports(t, "internal/editor") {
		if strings.HasPrefix(imp, repo+"/") && !slices.Contains(allowed, imp) {
			t.Errorf("internal/editor must not import %s", imp)
		}
	}
}

// TestSharedIsOnlyAFolder keeps internal/shared for small packages that both
// sides use: each has a name that says its job, and needs neither side.
func TestSharedIsOnlyAFolder(t *testing.T) {
	walkPackages(t, func(dir string, imports []string) {
		if dir == "internal/shared" {
			t.Error("internal/shared holds packages, not code")
		}
		if !inPackage(dir, "internal/shared") {
			return
		}
		for _, imp := range imports {
			if strings.HasPrefix(imp, repo+"/") && !inPackage(imp, repo+"/internal/shared") {
				t.Errorf("%s must not import %s", dir, imp)
			}
		}
	})
}

// TestSharedDataDependencies keeps protocol data independent of the code that
// reads, writes, or interprets it.
func TestSharedDataDependencies(t *testing.T) {
	for _, pkg := range []string{"internal/shared/protocol", "internal/shared/linediff", "internal/shared/actionargs", "internal/buffers/internal/fileio"} {
		for _, imp := range imports(t, pkg) {
			if strings.HasPrefix(imp, repo+"/") {
				t.Errorf("%s should be a leaf but imports %s", pkg, imp)
			}
		}
	}
	for _, pkg := range []string{"internal/server/entities", "internal/server/store", "internal/client", "internal/shared/options"} {
		for _, imp := range imports(t, pkg) {
			if !strings.HasPrefix(imp, repo+"/") || imp == repo+"/internal/shared/protocol" {
				continue
			}
			if pkg == "internal/server/store" && imp == repo+"/internal/server/entities" {
				continue
			}
			t.Errorf("%s must not import %s", pkg, imp)
		}
	}
}
