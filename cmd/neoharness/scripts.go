package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/luaapi"
	"github.com/MahammadAgayev/neoharness/internal/plugins"
	"github.com/MahammadAgayev/neoharness/internal/protocol"
	"github.com/MahammadAgayev/neoharness/internal/server"
	"github.com/MahammadAgayev/neoharness/internal/server/agent/claude"
	"github.com/MahammadAgayev/neoharness/internal/server/mcpserver"
)

type luaRuntime struct {
	*plugins.Engine
	mcp http.Handler
}

type serverScripts struct {
	h      *server.Server
	log    *slog.Logger
	path   string
	agents providers
	done   chan struct{}
	mu     sync.Mutex
	// loaded is the stamp of the files as Reload last read them.
	loaded  string
	closed  bool
	current atomic.Pointer[luaRuntime]
}

func (s *serverScripts) Actions() []protocol.Action { return s.current.Load().Actions() }

func (s *serverScripts) Call(ctx plugins.Ctx, name string, args map[string]any) (any, error) {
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
	s.loaded = s.stamp()
	var settings server.Config
	if s.current.Load() != nil {
		cfg, err := serverSettings()
		if err != nil {
			return err
		}
		if settings, err = s.agents.config(cfg); err != nil {
			return err
		}
	}
	src, readErr := os.ReadFile(s.path)
	if errors.Is(readErr, os.ErrNotExist) {
		readErr = nil
	}
	if readErr != nil && s.current.Load() != nil {
		return readErr
	}
	next, err := plugins.Prepare(s.h, s.log, filepath.Dir(s.path),
		plugins.Source{Name: plugins.DefaultsName, Text: luaapi.Defaults}, plugins.Source{Name: s.path, Text: string(src)})
	if old := s.current.Load(); old != nil {
		if err != nil {
			next.Close()
			return err
		}
		old.Close()
		s.h.SetSettings(settings)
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

// watchEvery is how often the server looks for a change of init.lua and the
// plugins. It polls, as init.lua is often a link into a dotfiles folder.
var watchEvery = time.Second

// watch reloads after init.lua or a plugin changes. It waits for two looks to
// agree, so it does not read a file that is still being written.
func (s *serverScripts) watch(every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
		}
		now := s.stamp()
		s.mu.Lock()
		changed := now != s.loaded && now == last
		s.mu.Unlock()
		last = now
		if !changed {
			continue
		}
		if err := s.Reload(); err != nil {
			// Nobody asked for this reload, so tell every TUI.
			ui := s.h.PluginUI()
			why, _, _ := strings.Cut(err.Error(), "\n")
			ui.Error = why + " (the config from before stays)"
			ui.Cmds = nil
			s.h.SetPluginUI(ui)
		}
	}
}

// stamp changes when init.lua or a file in plugins does.
func (s *serverScripts) stamp() string {
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.path), "plugins", "*.lua"))
	var out strings.Builder
	for _, f := range append(files, s.path) {
		if fi, err := os.Stat(f); err == nil {
			fmt.Fprintln(&out, f, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return out.String()
}

func (s *serverScripts) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	close(s.done)
	s.current.Load().Close()
}
