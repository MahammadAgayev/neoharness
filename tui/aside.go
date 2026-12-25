package tui

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// aside runs a program in the project folder on the whole terminal, as Vim
// runs an editor for a commit message, and draws the screen again when the
// program ends.
func (a *App) aside(command ...string) {
	if _, err := exec.LookPath(command[0]); err != nil {
		a.notify(command[0]+" is not installed", a.th.Alert)
		return
	}
	if err := a.s.Suspend(); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	err := a.runTTY(a.dir, command...)
	if rerr := a.s.Resume(); rerr != nil && err == nil {
		err = rerr
	}
	// The program may have set its own cursor shape.
	a.s.styled = false
	a.s.Sync()
	if err != nil {
		a.notify(command[0]+": "+err.Error(), a.th.Alert)
	}
}

// editAt opens a file in $VISUAL or $EDITOR at a line.
func (a *App) editAt(path string, line int) {
	editor := strings.Fields(os.Getenv("VISUAL"))
	if len(editor) == 0 {
		editor = strings.Fields(os.Getenv("EDITOR"))
	}
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	a.aside(append(editor, "+"+strconv.Itoa(line), path)...)
}

func runTTY(dir string, command ...string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The screen is on /dev/tty, which stdin may not be.
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		defer tty.Close()
		cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	}
	return cmd.Run()
}
