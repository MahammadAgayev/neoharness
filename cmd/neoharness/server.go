package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
)

// stopWait is how long `server stop` waits for the server to go. It gives its
// turns 5 seconds to end, then closes its servers.
const stopWait = 15 * time.Second

func cmdServer(args []string) error {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "serve":
		return serveServer()
	case "start":
		c, err := ensureServer()
		if err != nil {
			return err
		}
		return printStatus(c)
	case "stop":
		if err := stopServer(serverapi.Find()); err != nil {
			return err
		}
		fmt.Println("server stopped")
		return nil
	case "restart":
		c := serverapi.Find()
		if err := restartServer(c); err != nil {
			return err
		}
		return printStatus(c)
	case "status":
		c := serverapi.Find()
		if c.Ping() != nil {
			return errors.New("no server is running")
		}
		return printStatus(c)
	}
	return fmt.Errorf("unknown server command %q; the commands are start, stop, restart, status, serve", sub)
}

// serveServer runs the server in this process until a signal or a stop request.
func serveServer() error {
	asked := make(chan struct{}, 1)
	stop, err := startServer(func() {
		select {
		case asked <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	select {
	case <-sig:
	case <-asked:
	}
	stop()
	return nil
}

// ensureServer returns a client for the server on the socket, starting one in the
// background if none answers.
func ensureServer() (*serverapi.Client, error) {
	c := serverapi.Find()
	if c.Ping() == nil {
		return c, nil
	}
	return c, spawnServer(c)
}

// spawnServer starts `neoharness server serve` in a session of its own, so closing
// the terminal does not reach it, and waits until it answers.
func spawnServer(c *serverapi.Client) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(serverapi.SocketPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "server", "serve")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// The server outlives the folder it was started in, which may be removed.
	cmd.Dir, _ = os.UserHomeDir()
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-exited:
			// Another neoharness may have started one at the same moment.
			if c.Ping() == nil {
				return nil
			}
			// That one holds the lock before it answers: wait for it.
			if lock, err := lockHome(filepath.Join(dir, "server.lock")); err != nil {
				exited = nil
				continue
			} else {
				lock.Close()
			}
			return fmt.Errorf("the server did not start: %s", lastLine(logPath))
		case <-deadline:
			return fmt.Errorf("the server did not answer in 10 seconds; see %s", logPath)
		case <-time.After(50 * time.Millisecond):
			if c.Ping() == nil {
				return nil
			}
		}
	}
}

// restartServer stops the server, if one runs, and starts a new one. It reads
// the settings first: a server that works is better than one that cannot
// start.
func restartServer(c *serverapi.Client) error {
	if _, err := serverSettings(); err != nil {
		return err
	}
	if c.Ping() == nil {
		if err := stopServer(c); err != nil {
			return err
		}
	}
	return spawnServer(c)
}

func stopServer(c *serverapi.Client) error {
	info, err := c.Info()
	if err != nil {
		return errors.New("no server is running")
	}
	if err := c.StopServer(); err != nil {
		return fmt.Errorf("%w; a server of an older neoharness stops when the neoharness that runs it closes", err)
	}
	// The socket goes before the lock is free, so a server started right away
	// would find it taken. Wait for the process to go.
	for end := time.Now().Add(stopWait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if c.Ping() != nil && gone(info.PID) {
			return nil
		}
	}
	return fmt.Errorf("the server did not stop in %s", stopWait)
}

func printStatus(c *serverapi.Client) error {
	info, err := c.Info()
	if err != nil {
		return err
	}
	ws, err := c.Workspaces()
	if err != nil {
		return err
	}
	running := 0
	for _, w := range ws {
		running += w.Counts[model.StateRunning]
		if w.Coordinator == model.StateRunning {
			running++
		}
	}
	fmt.Printf("server   pid %d, up %s\n", info.PID, time.Since(info.Started).Round(time.Second))
	fmt.Printf("socket   %s\n", c.Socket())
	fmt.Printf("turns    %d running\n", running)
	if info.Version != "" {
		v := info.Version
		if own := version(); own != "" && own != v {
			v += " (this neoharness is " + own + "; run neoharness server restart)"
		}
		fmt.Printf("version  %s\n", v)
	}
	return nil
}

// version is the commit this binary was built from, empty without version
// control data.
func version() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if rev != "" && dirty {
		rev += "-dirty"
	}
	return rev
}

func lastLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return err.Error()
	}
	defer f.Close()
	last := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			last = l
		}
	}
	return last
}
