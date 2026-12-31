package app

import (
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
	// KeyTimeout calls timedOut(seq) on the event loop after d.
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
	th   *styled.Theme
	// spin is the frame of what animates.
	spin int
	root *node
	cur  *Window
	mode mode
	maps keyMaps
	keys keyState
	// reg is the unnamed register: every yank and delete, in any window.
	// ctrlR is <C-r> in Insert waiting for the register it names.
	reg   buffers.Register
	ctrlR bool
	// block is the block that c in block Visual took out: Insert types on
	// its first line, and <Esc> writes the same text on the others.
	block *blockChange
	// pasting says a paste comes in, as keys.
	pasting bool
	search  string
	// searchBack says the last search was ?, so n goes up.
	searchBack bool
}

type mode int

const (
	modeNormal mode = iota
	modeInsert
	modeVisual
	modeCommand
	modePicker
)

// keyMaps are the commands that keys run, by key sequence.
type keyMaps struct {
	binds map[string]func(int)
	// builtin are the Go bindings: Vim's keys.
	// baseBinds add defaults.lua's maps; a map that is not remap reaches
	// only those, and noremap counts such maps that run now.
	builtin   map[string]func(int)
	baseBinds map[string]func(int)
	noremap   int
	// ftBinds and ftBase are binds and baseBinds with each filetype's maps.
	ftBinds, ftBase map[string]map[string]func(int)
	// imaps are the Insert maps.
	imaps map[string]func(int)
}

// keyState is the command being typed, and the keys kept to type again.
type keyState struct {
	count   int
	pending []string
	// op is the operator that waits for what it works on, 0 when none does,
	// and opCount the count before it.
	op      byte
	opCount int
	pendSeq int
	// waiting takes the next character: what r f t m q and a text object name.
	waiting  func(r rune)
	waitKeys string // the keys typed before that character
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
	// recordInto is the register q is recording; macros holds each one's keys.
	recordInto rune
	macros     map[rune][]*tcell.EventKey
	lastMacro  rune
	playing    int
}
