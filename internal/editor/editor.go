// Package editor is Neovim's part of the app: windows and their layout, modes,
// keys, motions and operators over buffers. It knows no server and no terminal
// screen.
package editor

import (
	"maps"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/styled"
)

// Host is what the editor asks of the program around it: all that is not
// windows, text and keys.
type Host interface {
	// KeyFirst sees each key before the editor; true says it took the key.
	KeyFirst(k string) bool
	// ModeKey takes the keys of Command-line mode and of a picker.
	ModeKey(k string, ev *tcell.EventKey)
	// KeyTimeout calls TimedOut(seq) on the event loop after d.
	KeyTimeout(d time.Duration, seq int)
	Notify(text string, st tcell.Style)
	Copy(text string) error
	// TextWidth is the project's textwidth, 0 for none.
	TextWidth() int
	EqualAlways() bool

	// These are for a chat's prompt. MayWrite says Insert may start in b,
	// Typed that its text changed, and MenuKey that the menu over it took k.
	MayWrite(b *buffers.Buffer) bool
	Typed()
	MenuKey(k string) bool
	Send()
	// TakeBack brings the last message back to the prompt; false when there
	// is none.
	TakeBack(w *Window) bool
	StopTurn(session string)
	// DiffTake is do and dp.
	DiffTake()
}

// Editor is the windows, and the keys that move and change what they show. It
// knows no server: what is not text it asks of its Host.
type Editor struct {
	host Host
	Th   *styled.Theme
	// Spin is the frame of what animates.
	Spin int
	Root *node
	Cur  *Window
	Mode mode
	Maps keyMaps
	Keys keyState
	// Reg is the unnamed register: every yank and delete, in any window.
	// ctrlR is <C-r> in Insert waiting for the register it names.
	Reg   buffers.Register
	ctrlR bool
	// block is the block that c in block Visual took out: Insert types on
	// its first line, and <Esc> writes the same text on the others.
	block *blockChange
	// Pasting says a paste comes in, as keys.
	Pasting bool
	Search  string
	// SearchBack says the last search was ?, so n goes up.
	SearchBack bool
}

// New is an editor with Vim's keys, and with binds, the host's own.
func New(h Host, th *styled.Theme, binds map[string]func(int)) *Editor {
	ed := &Editor{host: h, Th: th}
	ed.Maps.builtin = ed.normalBindings()
	maps.Copy(ed.Maps.builtin, binds)
	return ed
}

type mode int

const (
	ModeNormal mode = iota
	ModeInsert
	ModeVisual
	ModeCommand
	ModePicker
)

// keyMaps are the commands that keys run, by key sequence.
type keyMaps struct {
	Binds map[string]func(int)
	// builtin are the Go bindings: Vim's keys.
	// baseBinds add defaults.lua's maps; a map that is not remap reaches
	// only those, and noremap counts such maps that run now.
	builtin   map[string]func(int)
	baseBinds map[string]func(int)
	noremap   int
	// ftBinds and ftBase are Binds and baseBinds with each filetype's maps.
	ftBinds, ftBase map[string]map[string]func(int)
	// imaps are the Insert maps.
	imaps map[string]func(int)
}

// keyState is the command being typed, and the keys kept to type again.
type keyState struct {
	Count   int
	pending []string
	// Op is the operator that waits for what it works on, 0 when none does,
	// and OpCount the count before it.
	Op      byte
	OpCount int
	PendSeq int
	// Waiting takes the next character: what r f t m q and a text object name.
	Waiting  func(r rune)
	WaitKeys string // the keys typed before that character
	lastFind string
	// iheld and ikeys are the keys that wait for an Insert map, iflush is
	// set while they go in as typed.
	iheld  []*tcell.EventKey
	ikeys  []string
	iflush bool
	// rec holds the keys of the change being typed in a file's source;
	// lastChange the last finished one, for `.`.
	rec        []*tcell.EventKey
	recRev     int
	recEditor  *buffers.Editor
	lastChange []*tcell.EventKey
	replaying  bool
	noRepeat   bool
	// RecordInto is the register q is recording; macros holds each one's keys.
	RecordInto rune
	macros     map[rune][]*tcell.EventKey
	lastMacro  rune
	playing    int
}
