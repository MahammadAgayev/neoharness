package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/MahammadAgayev/neoharness/tui"
)

func cmdTUI() error {
	dir, err := projectDir()
	if err != nil {
		return err
	}
	c, err := ensureHub()
	if err != nil {
		return err
	}
	return tui.Run(c, tui.Hub{
		Start: func() error {
			_, err := ensureHub()
			return err
		},
		Restart: func() error {
			if c.Ping() == nil {
				if err := stopHub(c); err != nil {
					return err
				}
			}
			return spawnHub(c)
		},
		Version: func() string {
			exe, err := os.Executable()
			if err != nil {
				return ""
			}
			return binaryVersion(exe)
		},
	}, dir)
}

// projectDir is the folder of the project neoharness runs in: the root of
// the git checkout, a worktree's own for a worktree, or else the folder.
func projectDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if root := strings.TrimSpace(string(out)); err == nil && root != "" {
		return filepath.FromSlash(root), nil
	}
	return wd, nil
}

// binaryVersion is the commit of the neoharness binary at exe, empty when it
// does not say.
func binaryVersion(exe string) string {
	out, err := exec.Command(exe, "version").Output()
	if v := strings.TrimSpace(string(out)); err == nil && v != "unknown" {
		return v
	}
	return ""
}
