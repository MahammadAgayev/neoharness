package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/luaapi"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
	"github.com/MahammadAgayev/neoharness/server"
	"github.com/MahammadAgayev/neoharness/server/agent"
	agentclaude "github.com/MahammadAgayev/neoharness/server/agent/claude"
	agentopencode "github.com/MahammadAgayev/neoharness/server/agent/opencode"
	"github.com/MahammadAgayev/neoharness/server/apiserver"
	"github.com/MahammadAgayev/neoharness/server/mcpserver"
	"github.com/MahammadAgayev/neoharness/server/script"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// logOut is where the server logs. Never the terminal: the TUI owns it.
var logOut io.Writer = io.Discard

// startServer runs the server in this process: the local API on the socket, which
// every neoharness shares, and MCP on a free port. asked is called when a
// client asks the server to stop. stop cancels the running turns and waits for
// them to end.
func startServer(asked func()) (stop func(), err error) {
	sock := serverapi.SocketPath()
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(filepath.Dir(sock), "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	logOut = logFile
	// Two servers on one home would write over each other's sessions. The
	// lock of a neoharness from before the rename is held too, so an older
	// server and this one never run together.
	lock, err := lockHome(filepath.Join(filepath.Dir(sock), "server.lock"))
	if err != nil {
		logFile.Close()
		return nil, fmt.Errorf("another server runs on %s: %w", filepath.Dir(sock), err)
	}
	oldLock, err := lockHome(filepath.Join(filepath.Dir(sock), "hub.lock"))
	if err != nil {
		lock.Close()
		logFile.Close()
		return nil, fmt.Errorf("the server of an older neoharness runs on %s: neoharness server stop stops it: %w", filepath.Dir(sock), err)
	}
	defer func() {
		if err != nil {
			lock.Close()
			oldLock.Close()
		}
	}()

	// Read when the server starts, so a server taken over from another neoharness
	// gets this machine's init.lua as it is now.
	cfg, err := serverSettings()
	if err != nil {
		logFile.Close()
		return nil, err
	}
	// One provider per kind, which all agents of that kind share. Every agent
	// is ready, so :setlocal can choose any of them.
	providers := map[string]agent.Provider{}
	agents := map[string]configured{}
	defaults := map[string]server.Defaults{}
	for name, a := range cfg.Agents {
		kind := cfg.Kind(name)
		newProvider, ok := kinds[kind]
		if !ok {
			logFile.Close()
			return nil, fmt.Errorf("agent %q: there is no kind %q; the kinds are %s", name, kind, strings.Join(slices.Sorted(maps.Keys(kinds)), ", "))
		}
		if providers[kind] == nil {
			providers[kind] = newProvider()
		}
		agents[name] = configured{provider: providers[kind], settings: agent.Settings{Command: a.Command, Permissions: a.Permissions}}
		defaults[name] = server.Defaults{Model: a.Model, Effort: a.Effort, ContextWindow: a.ContextWindow}
	}
	mcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logFile.Close()
		return nil, err
	}
	port := mcpLn.Addr().(*net.TCPAddr).Port
	// An older server holds no lock, but it answers.
	for _, s := range []string{sock, serverapi.LegacySocketPath()} {
		if serverapi.New(s).Ping() == nil {
			mcpLn.Close()
			logFile.Close()
			return nil, fmt.Errorf("another server runs on %s", filepath.Dir(sock))
		}
	}
	// A socket file left here belongs to a server that died without
	// cleaning up.
	_ = os.Remove(sock)
	_ = os.Remove(serverapi.LegacySocketPath())
	apiLn, err := net.Listen("unix", sock)
	if err != nil {
		mcpLn.Close()
		logFile.Close()
		return nil, err
	}
	// The socket drives agents that edit code; it is nobody's business but
	// its owner's.
	_ = os.Chmod(sock, 0o600)

	if err := workspace.Migrate(); err != nil {
		apiLn.Close()
		mcpLn.Close()
		logFile.Close()
		return nil, err
	}

	h, err := server.New(server.Config{MCPPort: port, Agents: defaults, Coordinator: cfg.Coordinator, Sessions: cfg.Sessions,
		Factory: agentFactory(agents), Files: listFiles, Branch: gitBranch, Shell: runShell,
		ReopenCompact: cfg.ReopenCompact, CompactWarn: cfg.CompactWarn,
		AutoCompact: cfg.AutoCompact, NoTodos: cfg.NoTodos, Progress: cfg.Progress, TextWidth: cfg.TextWidth})
	if err != nil {
		apiLn.Close()
		mcpLn.Close()
		logFile.Close()
		return nil, err
	}

	// The scripts start after the server, as their actions call it. An error in
	// init.lua is logged: the settings read above already passed.
	initPath := filepath.Join(filepath.Dir(sock), "init.lua")
	initSrc, _ := os.ReadFile(initPath)
	eng, err := script.New(h, logf, script.Source{Name: "defaults.lua", Text: luaapi.Defaults},
		script.Source{Name: initPath, Text: string(initSrc)})
	if err != nil {
		logf("%v", err)
	}

	mcpMux := http.NewServeMux()
	mcpMux.Handle("/mcp", mcpserver.Handler(h, agentclaude.Prompt{}))
	mcpSrv := &http.Server{Handler: mcpMux}
	info := serverapi.Info{Version: version(), PID: os.Getpid(), Started: time.Now()}
	apiSrv := &http.Server{Handler: apiserver.Handler(h, info, asked, eng)}
	go mcpSrv.Serve(mcpLn)
	go apiSrv.Serve(apiLn)

	logf("server up · api %s · mcp 127.0.0.1:%d", sock, port)
	logf("workspaces in %s", workspace.Root())
	go logUpdates(h)

	return func() {
		logf("server stopping")
		eng.Close()
		// Turns end first, so their final events still reach anyone listening.
		h.Close()
		for _, p := range providers {
			p.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = apiSrv.Shutdown(ctx)
		_ = mcpSrv.Shutdown(ctx)
		_ = os.Remove(sock)
		lock.Close()
		oldLock.Close()
		logFile.Close()
	}, nil
}

// serverSettings reads init.lua. The error is one line, without Lua's traceback.
func serverSettings() (luaapi.ServerSettings, error) {
	cfg, err := luaapi.ReadServerSettings(filepath.Join(filepath.Dir(serverapi.SocketPath()), "init.lua"))
	if err == nil {
		err = cfg.Check()
	}
	if err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		return cfg, errors.New(first)
	}
	return cfg, nil
}

// kinds are the agent adapters init.lua can name as an agent's kind.
var kinds = map[string]func() agent.Provider{
	"claude":   func() agent.Provider { return agentclaude.NewProvider() },
	"opencode": func() agent.Provider { return agentopencode.NewProvider() },
}

// configured is an agent of the config: its kind's provider and what it runs.
type configured struct {
	provider agent.Provider
	settings agent.Settings
}

// agentFactory builds a session's agent.
func agentFactory(agents map[string]configured) server.AgentFactory {
	return func(name string, _ workspace.Workspace, _ workspace.Session) agent.Agent {
		c := agents[name]
		return c.provider.Agent(c.settings)
	}
}

// logUpdates writes a line per session state change, so hub.log is a readable
// record of what happened.
func logUpdates(h *server.Server) {
	ch, stop := h.Subscribe()
	defer stop()
	last := map[string]string{}
	for u := range ch {
		if u.View == nil {
			continue
		}
		key := u.Workspace + "/" + u.Session
		s := string(u.View.State)
		if last[key] != s {
			last[key] = s
			logf("%s  %s", key, s)
		}
	}
}

func logf(format string, args ...any) {
	fmt.Fprintf(logOut, "%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}
