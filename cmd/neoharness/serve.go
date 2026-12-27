package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/server"
	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	agentclaude "github.com/MahammadAgayev/neoharness/internal/server/agent/claude"
	agentopencode "github.com/MahammadAgayev/neoharness/internal/server/agent/opencode"
	"github.com/MahammadAgayev/neoharness/internal/server/apiserver"
	"github.com/MahammadAgayev/neoharness/internal/server/workspace"
	"github.com/MahammadAgayev/neoharness/internal/serverapi"
)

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
	level := slog.LevelError
	levelName := strings.TrimSpace(os.Getenv("NEOHARNESS_LOG_LEVEL"))
	var levelErr error
	if levelName != "" {
		levelErr = level.UnmarshalText([]byte(levelName))
		if levelErr != nil {
			level = slog.LevelError
		}
	}
	logger := slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: level}))
	if levelErr != nil {
		logger.Error("invalid NEOHARNESS_LOG_LEVEL; using error", "value", levelName)
	}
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

	h, err := server.New(server.Config{MCPPort: port, Agents: defaults, Sessions: cfg.Sessions,
		Factory: agentFactory(agents), Files: listFiles, Branch: gitBranch, Shell: runShell,
		AutoCompact: cfg.AutoCompact, TextWidth: cfg.TextWidth, DeferStart: true})
	if err != nil {
		apiLn.Close()
		mcpLn.Close()
		logFile.Close()
		return nil, err
	}

	// The first load keeps what it could load and reports any error.
	scripts := &serverScripts{h: h, log: logger, path: filepath.Join(filepath.Dir(sock), "init.lua")}
	_ = scripts.Reload()
	h.SetTurnContext(scripts.TurnContext)

	mcpMux := http.NewServeMux()
	mcpMux.Handle("/mcp", scripts)
	mcpLog := logger.With("listener", "mcp")
	mcpSrv := &http.Server{Handler: mcpMux, ErrorLog: slog.NewLogLogger(mcpLog.Handler(), slog.LevelError)}
	info := serverapi.Info{Version: version(), PID: os.Getpid(), Started: time.Now()}
	apiLog := logger.With("listener", "api")
	apiSrv := &http.Server{
		Handler:  apiserver.Handler(h, info, asked, scripts),
		ErrorLog: slog.NewLogLogger(apiLog.Handler(), slog.LevelError),
	}
	stopLogging := logSessionStates(h, logger)
	go serveHTTP(mcpSrv, mcpLn, mcpLog)
	h.Start()
	go serveHTTP(apiSrv, apiLn, apiLog)
	logger.Info("server started", "socket", sock, "mcp_address", mcpLn.Addr().String(), "workspaces", workspace.Root())

	return func() {
		logger.Info("server stopping")
		scripts.Close()
		// Turns end first, so their final events still reach anyone listening.
		h.Close()
		for _, p := range providers {
			p.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := apiSrv.Shutdown(ctx); err != nil {
			apiLog.Warn("listener did not shut down cleanly", "error", err)
		}
		if err := mcpSrv.Shutdown(ctx); err != nil {
			mcpLog.Warn("listener did not shut down cleanly", "error", err)
		}
		stopLogging()
		_ = os.Remove(sock)
		lock.Close()
		oldLock.Close()
		logFile.Close()
	}, nil
}

func serveHTTP(srv *http.Server, ln net.Listener, logger *slog.Logger) {
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		logger.Error("listener stopped unexpectedly", "error", err)
	}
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

func logSessionStates(h *server.Server, logger *slog.Logger) func() {
	if !logger.Enabled(context.Background(), slog.LevelDebug) {
		return func() {}
	}
	ch, stop := h.Subscribe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		last := map[[2]string]string{}
		for u := range ch {
			if u.View == nil {
				continue
			}
			key := [2]string{u.Workspace, u.Session}
			state := string(u.View.State)
			if last[key] != state {
				last[key] = state
				logger.Debug("session state changed", "project", u.Workspace, "session", u.Session, "state", state)
			}
		}
	}()
	return func() {
		stop()
		<-done
	}
}
