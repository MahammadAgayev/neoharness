// Package buffers holds what a window can show: an open file, a chat, git's
// changes, help, or lines that something else made. A buffer knows its data
// and draws itself as lines; windows, keys and the screen are the TUI's.
package buffers

import "github.com/MahammadAgayev/neoharness/internal/styled"

// BufKind is what a buffer shows. Every view in the TUI is a buffer; the
// kind decides how it is filled and what <CR> does on a line.
type BufKind int

const (
	KindSessions BufKind = iota
	KindChat
	KindMessages
	KindHelp
	KindFile
	// KindDiff is the disk copy of a file beside its unsaved edits in
	// diff mode.
	KindDiff
	KindPlugin
	// KindTool is what tool calls did, read-only: a diff or an output.
	KindTool
	// KindGit is :stage, the project's work tree with its diffs inline.
	KindGit
	// KindReview is :diff, one chunk at a time.
	KindReview
)

// Buffer is what a window shows: a name, and the content under it.
type Buffer struct {
	Name      string
	Kind      BufKind
	Workspace string
	Session   string
	// Title is what the status line says, when it is not the kind.
	Title string
	Content
	// Marks are m's places, a line and a column; ' is the place before the
	// last jump.
	Marks map[rune][2]int
}

// Content is what a buffer holds: an Editor for a file, a Chat, a Stage, a
// Review, a Help, or a Scratch of lines that something else made.
type Content interface {
	// Lines is the content at width w; spin is the frame of what animates.
	Lines(w int, th *styled.Theme, spin int) []styled.Line
	// Live says something in it animates.
	Live() bool
	// Toggle opens or closes the fold at a block; false when none is there.
	Toggle(block int) bool
}

func New(name string, kind BufKind, c Content) *Buffer {
	return &Buffer{Name: name, Kind: kind, Content: c}
}

// SetLines makes the buffer hold these lines.
func (b *Buffer) SetLines(lines []styled.Line) { b.Content = &Scratch{lines: lines} }

// Chat is the buffer's transcript, nil when it holds something else.
func (b *Buffer) Chat() *Chat { c, _ := b.Content.(*Chat); return c }

// Edit is the open file's text, nil when the buffer is no file.
func (b *Buffer) Edit() *Editor { e, _ := b.Content.(*Editor); return e }

// Prompt is where the person writes to the session, nil outside a chat.
func (b *Buffer) Prompt() *Prompt {
	if c := b.Chat(); c != nil {
		return c.Prompt
	}
	return nil
}

// Changes are the rows where a change starts, for ]c and [c.
func (b *Buffer) Changes() []int {
	if c, ok := b.Content.(interface{ ChangeRows() []int }); ok {
		return c.ChangeRows()
	}
	return nil
}

// Stage and Review are the content of :stage and :diff, nil in others.
func (b *Buffer) Stage() *Stage   { s, _ := b.Content.(*Stage); return s }
func (b *Buffer) Review() *Review { r, _ := b.Content.(*Review); return r }
