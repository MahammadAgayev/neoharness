// Package tui is the terminal: the screen and what is drawn on it, the queue
// of events, and the clipboard. It knows nothing of buffers, windows or
// sessions.
package tui

import (
	"os"
	"os/exec"

	"github.com/gdamore/tcell/v2"
)

// Screen keeps a frame of its own in front of tcell. tcell's Clear marks every
// cell dirty, so a frame that clears and draws the same text again sent the
// whole screen: each spinner frame was more than a kilobyte. Screen collects
// a frame and passes on only the cells that changed since the last one.
//
// It also draws the block cursor itself, in reverse video, and keeps the
// terminal's cursor hidden. tcell hides, moves, shows and restyles the cursor
// on every frame; without synchronized output (tmux without the sync
// feature) the terminal shows each step, and the cursor shivers while a
// spinner runs. A cell cannot draw a line, so the line cursor of Insert,
// Bar, is the terminal's own, steady, with no blink.
type Screen struct {
	Bar        bool
	scr        tcell.Screen
	w, h       int
	next, last []cell
	cx, cy     int
	styled     bool
	// events is one queue for what the terminal sends and what the program
	// posts, so they come in the order they happened. done closes with the
	// screen.
	events chan tcell.Event
	done   chan struct{}
}

type cell struct {
	r    rune
	comb string
	st   tcell.Style
}

// New draws on s, which is ready to use.
func New(s tcell.Screen) *Screen {
	s.HideCursor()
	c := &Screen{
		scr: s, cx: -1, cy: -1,
		events: make(chan tcell.Event, 256), done: make(chan struct{}),
	}
	go func() {
		for ev := s.PollEvent(); ev != nil; ev = s.PollEvent() {
			c.Post(ev)
		}
	}()
	return c
}

// Open takes the terminal the program runs on.
func Open() (*Screen, error) {
	s, err := newScreen()
	if err != nil {
		return nil, err
	}
	if err := s.Init(); err != nil {
		return nil, err
	}
	c := New(s)
	// Grapheme cluster mode (2027): the terminal measures emoji and joined
	// characters as one cluster, as uniseg does here, so columns line up. A
	// terminal without it ignores the request. tcell does not send it.
	c.Write([]byte("\x1b[?2027h"))
	s.EnablePaste()
	// Clicks, the wheel and drags. The terminal still selects text with
	// Shift (or Option) held.
	s.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
	// Focus tells when the person comes back.
	s.EnableFocus()
	return c, nil
}

// Close gives the terminal back.
func (c *Screen) Close() {
	c.Write([]byte("\x1b[?2027l"))
	c.scr.Fini()
	close(c.done)
}

// Write sends bytes that tcell has no call for to the terminal.
func (c *Screen) Write(b []byte) {
	if tty, ok := c.scr.Tty(); ok {
		_, _ = tty.Write(b)
	}
}

// Poll waits for the next event; nil says the screen is closed.
func (c *Screen) Poll() tcell.Event {
	select {
	case ev := <-c.events:
		return ev
	case <-c.done:
		return nil
	}
}

// Pending says Poll has an event now, or in a moment.
func (c *Screen) Pending() bool { return len(c.events) > 0 || c.scr.HasPendingEvent() }

// Post gives ev to the event loop, and waits while its queue is full, so no
// event is lost. The event loop itself must not call it: nothing would empty
// the queue.
func (c *Screen) Post(ev tcell.Event) {
	select {
	case c.events <- ev:
	case <-c.done:
	}
}

func (c *Screen) Size() (w, h int)      { return c.scr.Size() }
func (c *Screen) Colors() int           { return c.scr.Colors() }
func (c *Screen) SetTitle(t string)     { c.scr.SetTitle(t) }
func (c *Screen) SetClipboard(s string) { c.scr.SetClipboard([]byte(s)) }

// Aside gives the terminal to run, then draws the screen again.
func (c *Screen) Aside(run func() error) error {
	if err := c.scr.Suspend(); err != nil {
		return err
	}
	err := run()
	if rerr := c.scr.Resume(); rerr != nil && err == nil {
		err = rerr
	}
	// The program may have set its own cursor shape.
	c.styled = false
	c.Sync()
	return err
}

// Run runs a program on the terminal, in dir, and waits for it.
func Run(dir string, command ...string) error {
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

func (c *Screen) Clear() {
	w, h := c.scr.Size()
	if w != c.w || h != c.h {
		c.w, c.h = w, h
		c.next, c.last = make([]cell, w*h), nil
	}
	for i := range c.next {
		c.next[i] = cell{r: ' '}
	}
	c.cx, c.cy = -1, -1
}

func (c *Screen) SetContent(x, y int, r rune, comb []rune, st tcell.Style) {
	if x >= 0 && y >= 0 && x < c.w && y < c.h {
		c.next[y*c.w+x] = cell{r, string(comb), st}
	}
}

func (c *Screen) ShowCursor(x, y int) { c.cx, c.cy = x, y }

func (c *Screen) HideCursor() { c.cx, c.cy = -1, -1 }

func (c *Screen) Show() {
	on := c.cx >= 0 && c.cy >= 0 && c.cx < c.w && c.cy < c.h
	if on && !c.Bar {
		i := c.cy*c.w + c.cx
		c.next[i].st = c.next[i].st.Reverse(true)
	}
	if on && c.Bar {
		if !c.styled {
			c.scr.SetCursorStyle(tcell.CursorStyleSteadyBar)
			c.styled = true
		}
		c.scr.ShowCursor(c.cx, c.cy)
	} else {
		c.scr.HideCursor()
	}
	for i, n := range c.next {
		if c.last != nil && c.last[i] == n {
			continue
		}
		c.scr.SetContent(i%c.w, i/c.w, n.r, []rune(n.comb), n.st)
	}
	c.last = append(c.last[:0], c.next...)
	c.scr.Show()
}

// Sync draws the whole screen again, after a resize or when the terminal
// lost what was on it.
func (c *Screen) Sync() {
	c.last = nil
	c.scr.Sync()
}
