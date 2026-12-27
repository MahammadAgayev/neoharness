package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server"
	"github.com/MahammadAgayev/neoharness/internal/server/agent/claude"
	"github.com/MahammadAgayev/neoharness/internal/server/mcpserver"
	"github.com/MahammadAgayev/neoharness/internal/server/script"
)

type luaRuntime struct {
	*script.Engine
	mcp http.Handler
}

type serverScripts struct {
	h       *server.Server
	log     *slog.Logger
	path    string
	mu      sync.Mutex
	closed  bool
	current atomic.Pointer[luaRuntime]
}

func (s *serverScripts) Actions() []protocol.Action { return s.current.Load().Actions() }

func (s *serverScripts) Call(ctx script.Ctx, name string, args map[string]any) (any, error) {
	return s.current.Load().Call(ctx, name, args)
}

func (s *serverScripts) TurnContext(ctx context.Context, target protocol.PluginTarget) []string {
	return s.current.Load().TurnContext(ctx, target)
}

func (s *serverScripts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.current.Load().mcp.ServeHTTP(w, r)
}

func (s *serverScripts) Reload() (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("the server is stopping")
	}
	defer func() {
		if err != nil {
			s.log.Error("could not load Lua configuration", "path", s.path, "error", err)
		}
	}()
	src, readErr := os.ReadFile(s.path)
	if errors.Is(readErr, os.ErrNotExist) {
		readErr = nil
	}
	if readErr != nil && s.current.Load() != nil {
		return readErr
	}
	next, err := script.Prepare(s.h, s.log, filepath.Dir(s.path),
		script.Source{Name: script.DefaultsName, Text: luaapi.Defaults}, script.Source{Name: s.path, Text: string(src)})
	if old := s.current.Load(); old != nil {
		if err != nil {
			next.Close()
			return err
		}
		old.Close()
	}
	s.h.SetPluginPrompts(next.Prompts())
	s.current.Store(&luaRuntime{next, mcpserver.Handler(s.h, claude.Prompt{}, next)})
	ui := next.UI()
	if err != nil {
		ui.Error = err.Error()
	}
	s.h.SetPluginUI(ui)
	next.Start()
	return errors.Join(readErr, err)
}

func (s *serverScripts) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.current.Load().Close()
}
