// Package prompts holds the system prompts of server sessions: the coordinator
// of a workspace and its sessions.
package prompts

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed coordinator.md
var coordinatorMD string

//go:embed session.md
var sessionMD string

//go:embed compact.md
var compactMD string

// SessionInput is what a server session's system prompt depends on.
type SessionInput struct {
	Workspace string
	Name      string
	Location  string
	// Coordinator says the project has one, for a session's prompt.
	Coordinator bool
}

// Coordinator is the system prompt for a project's coordinator.
func Coordinator(in SessionInput) string { return fill(coordinatorMD, in) }

// Session is the system prompt for a session.
func Session(in SessionInput) string {
	from, task, board := "the person or from other sessions", "", "`workspace_status()`\n  shows your state."
	if in.Coordinator {
		from = "the person, from the coordinator, or from other\nsessions"
		task = " The coordinator splits the work\ninto sessions and keeps its overall status."
		board = "the board\n  shows your state and recent changes. You cannot message the coordinator."
	}
	return fill(strings.NewReplacer("{{from}}", from, "{{task}}", task, "{{board}}", board).Replace(sessionMD), in)
}

// Wake is the message a session gets when the wake-up it asked for comes.
func Wake(note string) string {
	if note = strings.TrimSpace(note); note == "" {
		return "You asked to be woken now."
	}
	return "You asked to be woken now: " + note
}

// Compact asks a session for the summary a new session starts from, as
// /compact. focus is what the person typed after /compact.
func Compact(focus string) string {
	if focus = strings.TrimSpace(focus); focus != "" {
		focus = "\nFocus on: " + focus + "\n"
	}
	return strings.Replace(compactMD, "{{focus}}", focus, 1)
}

// Compacted starts the first message of the session after /compact.
func Compacted(summary string) string {
	return "This conversation continues an earlier session that was compacted. Its summary:\n\n" + summary
}

// Shell is a command the user ran with `!` and its output, for the next
// message. bash-input and bash-stdout are the tags of Claude Code's own
// shell mode.
func Shell(command, out string, exit int) string {
	s := "<bash-input>" + command + "</bash-input>\n<bash-stdout>" + out + "</bash-stdout>"
	if exit != 0 {
		s += "\n<bash-exit-code>" + strconv.Itoa(exit) + "</bash-exit-code>"
	}
	return s
}

// TakenBack tells a session that the person took back a message it began
// to work on.
func TakenBack(text string) string {
	return "The person stopped your turn and took back this message; do not act on it:\n> " + strings.ReplaceAll(text, "\n", "\n> ")
}

// ArtifactEdited tells a session what the person changed in an artifact,
// from version from to version to. An empty diff means it was too long to
// send: the counts and sections stand in for it.
func ArtifactEdited(name string, from, to int, diff string, sections []string, added, removed int) string {
	head := fmt.Sprintf("The person edited the artifact %s (v%d → v%d).", name, from, to)
	if diff == "" {
		where := ""
		if len(sections) > 0 {
			where = " Under: " + strings.Join(sections, " · ") + "."
		}
		return fmt.Sprintf("%s %d lines added, %d removed.%s Read it with read_artifact before you change it.", head, added, removed, where)
	}
	return head + " The change, as a unified diff:\n\n```diff\n" + diff + "\n```\n\nKeep their changes when you write it again."
}

// ArtifactStarted tells a session the person started a document for the
// project. text is empty when it is too long to
// send.
func ArtifactStarted(name, text string) string {
	head := fmt.Sprintf("The person started the artifact %s. It is their document for this workspace: work from it, and keep it true as the work moves, what is done, what is in progress, what is next. Keep their words when you write it again.", name)
	if text == "" {
		return head + " Read it with read_artifact."
	}
	return head + "\n\n```markdown\n" + text + "\n```"
}

// replyLimit keeps the board short: it starts every coordinator turn.
const replyLimit = 200

// Wait is what a waiting session waits for. Permission is the tool and what
// it would do.
type Wait struct {
	Permission string
	Paused     bool
}

// News is what changed in a session since the coordinator's last board.
type News struct {
	Plugins   []string
	Artifacts []string
	Reply     string
}

// BoardSession is one session on the board.
type BoardSession struct {
	Name, State string
	Wait        Wait
	Failed      string
	Plugins     []string
	News        News
}

// BoardLine is one session on the board: its state, what it waits for, why
// its last turn failed, its plugin summaries, and what is new since the
// coordinator's last board. A failure shows until the session runs again,
// as the session needs someone until then.
func BoardLine(t BoardSession) string {
	s := "- " + t.Name + ": " + t.State + "."
	part := func(label, text string) {
		if text = clip(text, replyLimit); text != "" {
			s += " " + label + ": " + sentence(text)
		}
	}
	switch {
	case t.Wait.Permission != "":
		part("Waits for permission", t.Wait.Permission)
	case t.Wait.Paused:
		s += " Paused by the person."
	}
	part("Last turn failed", t.Failed)
	for _, text := range t.Plugins {
		if text = clip(text, replyLimit); text != "" {
			s += " " + sentence(text)
		}
	}
	var news []string
	news = append(news, t.News.Plugins...)
	if len(t.News.Artifacts) > 0 {
		news = append(news, "wrote "+strings.Join(t.News.Artifacts, ", "))
	}
	if r := clip(t.News.Reply, replyLimit); r != "" {
		news = append(news, "reply: "+r)
	}
	if len(news) > 0 {
		s += "\n  New: " + sentence(strings.Join(news, "; "))
	}
	return s
}

// sentence ends s with one full stop.
func sentence(s string) string {
	if strings.HasSuffix(s, "…") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return strings.TrimRight(s, ".") + "."
}

// Board starts a coordinator turn with every open session.
func Board(lines []string) string {
	return "Sessions:\n" + strings.Join(lines, "\n")
}

// clip puts s on one line and cuts it to n runes.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}

func fill(tmpl string, in SessionInput) string {
	return strings.NewReplacer(
		"{{workspace}}", in.Workspace,
		"{{name}}", in.Name,
		"{{location}}", in.Location,
	).Replace(tmpl)
}
