package tui

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// ClipboardImage reads a picture from the system clipboard.
func ClipboardImage() ([]byte, error) {
	none := errors.New("the clipboard holds no image")
	switch runtime.GOOS {
	case "darwin":
		// AppleScript writes it as «data PNGf89504E…».
		out, err := exec.Command("osascript", "-e", "the clipboard as «class PNGf»").Output()
		s, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "«data PNGf")
		if err != nil || !ok {
			return nil, none
		}
		return hex.DecodeString(strings.TrimSuffix(s, "»"))
	case "linux":
		cmd := exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-o")
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			cmd = exec.Command("wl-paste", "--type", "image/png")
		}
		out, err := cmd.Output()
		if err != nil || len(out) == 0 {
			return nil, fmt.Errorf("the clipboard holds no image, or %s is missing", cmd.Args[0])
		}
		return out, nil
	}
	return nil, errors.New("no clipboard here · :image <file> takes a file")
}

// LocalCopy is how to reach the clipboard without the terminal; nil when
// there is no way, or when the person's clipboard is on another machine.
func LocalCopy() func(string) error {
	if runtime.GOOS != "darwin" || os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return nil
	}
	return func(s string) error {
		cmd := exec.Command("pbcopy")
		// Without a UTF-8 locale pbcopy reads the text as Mac Roman.
		cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
		cmd.Stdin = strings.NewReader(s)
		return cmd.Run()
	}
}
