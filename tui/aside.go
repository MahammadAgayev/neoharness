package tui

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// aside runs a program in the project folder on the whole terminal, as Vim
// runs an editor for a commit message, and draws the screen again when the
// program ends.
func (a *App) aside(command ...string) {
	a.asideAt(a.dir, command...)
}

func (a *App) asideAt(dir string, command ...string) {
	if _, err := exec.LookPath(command[0]); err != nil {
		a.notify(command[0]+" is not installed", a.th.Alert)
		return
	}
	if err := a.s.Suspend(); err != nil {
		a.notify(err.Error(), a.th.Alert)
		return
	}
	err := a.runTTY(dir, command...)
	if rerr := a.s.Resume(); rerr != nil && err == nil {
		err = rerr
	}
	// The program may have set its own cursor shape.
	a.s.styled = false
	a.s.Sync()
	// tcell's queue dropped the server's updates it could not hold meanwhile.
	// Those it held come first, so the server's state is not shown twice.
	for a.s.HasPendingEvent() {
		a.take(a.s.PollEvent())
	}
	a.resync()
	if err != nil {
		a.notify(command[0]+": "+err.Error(), a.th.Alert)
	}
}

// git is :Git: fugitive in the person's Neovim, on the project, with the
// arguments of :Git. :q comes back.
func (a *App) git(args string) {
	if _, err := exec.LookPath("nvim"); err != nil {
		a.notify(":Git needs Neovim: nvim is not installed", a.th.Alert)
		return
	}
	if !hasFugitive() {
		a.notify(":Git needs the fugitive plugin in your Neovim: github.com/tpope/vim-fugitive", a.th.Alert)
		return
	}
	a.aside("nvim", "-c", strings.TrimSpace("Git "+args), "-c", "only")
}

// hasFugitive asks Neovim, without a screen, whether it has :Git.
var hasFugitive = func() bool {
	// A config that waits for a key would hold the TUI.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "nvim", "--headless", "-c", `if exists(":Git") | qa | else | cq | endif`).Run() == nil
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
