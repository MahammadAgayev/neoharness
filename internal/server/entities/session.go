package entities

import (
	"errors"
	"fmt"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/protocol"
)

// Message is one queued input for a session.
type Message struct {
	From string    `json:"from"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// Compact marks a /compact request; Text is what to focus on.
	Compact bool `json:"compact,omitempty"`
	// Shown says the message is in the transcript: it goes there when the
	// turn that reads it starts, not when it is queued.
	Shown bool `json:"shown,omitempty"`
	// Images are the names SaveImage gave the message's images, in order.
	Images []string `json:"images,omitempty"`
}

// Rule is an "allow always" answer: a call of the tool with the same scope
// goes ahead without asking. Rules saved before scopes, with a prefix, load
// with no scope and match nothing, so their broad allow ends.
type Rule struct {
	Tool  string `json:"tool"`
	Scope string `json:"scope,omitempty"`
}

// Session is the persisted part of a session. The visible state is derived from
// these fields by the server, not stored, so it cannot drift from them.
type Session struct {
	SessionPlugins      protocol.PluginState `json:"sessionPlugins,omitempty"`
	ConversationPlugins protocol.PluginState `json:"conversationPlugins,omitempty"`
	Name                string               `json:"name"`
	Location            protocol.Location    `json:"location"`
	// Conversation is the agent conversation this session resumes. Started says
	// whether a turn has created it yet.
	Conversation string `json:"conversation"`
	Started      bool   `json:"started"`
	// Token identifies this session to the MCP server.
	Token string `json:"token"`

	Resolved bool `json:"resolved,omitempty"`
	// Asking, AskedAt, Paused, Failed and FailedAt are what a session kept before the journal held it; the
	// server only reads them, to move them to the journal.
	Asking  string    `json:"asking,omitempty"`
	AskedAt time.Time `json:"askedAt,omitzero"`
	Paused  bool      `json:"paused,omitempty"`

	// WakeAt is when the session asked to be woken, with WakeNote as the
	// reason; zero is never.
	WakeAt   time.Time `json:"wakeAt,omitzero"`
	WakeNote string    `json:"wakeNote,omitempty"`

	Queue []Message `json:"queue"`
	// InFlight is the batch the current turn is working on. Non-empty on load
	// means the server died mid-turn.
	InFlight []Message `json:"inFlight,omitempty"`

	Rules []Rule `json:"rules,omitempty"`
	// AgentTurns counts turns in a row that no user message started.
	AgentTurns int `json:"agentTurns,omitempty"`
	// Turns holds the start times of recent turns, for the activity line.
	Turns []time.Time `json:"turns,omitempty"`
	// Commands is the slash commands its last turn reported.
	Commands []string `json:"commands,omitempty"`
	// CommandHelp is a line about some of them, by name.
	CommandHelp map[string]string `json:"commandHelp,omitempty"`
	// Model and Context are as of its last turn; Cost adds up every turn.
	Model              string `json:"model,omitempty"`
	Context            int    `json:"context,omitempty"`
	ModelContextWindow int    `json:"modelContextWindow,omitempty"`
	// Older sessions saved the window after applying the configured cap.
	LegacyContextWindow int     `json:"contextWindow,omitempty"`
	Cost                float64 `json:"cost,omitempty"`
	// ModelChoice and Effort are what /model and /effort chose; empty is
	// Claude's default.
	ModelChoice string `json:"modelChoice,omitempty"`
	Effort      string `json:"effort,omitempty"`
	// Summary is what /compact left for the next session's first message.
	Summary string `json:"summary,omitempty"`
	// Shell holds `!` commands and their output for the next turn's prompt.
	Shell []string `json:"shell,omitempty"`
	// Reply is the start of the last turn's reply, for the
	// sessions pane.
	Reply    string    `json:"reply,omitempty"`
	Failed   string    `json:"failed,omitempty"`
	FailedAt time.Time `json:"failedAt,omitzero"`
	News     *News     `json:"news,omitempty"`

	Since     time.Time `json:"since"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Resolve closes the session and clears messages and wake-ups that were queued.
func (s *Session) Resolve() bool {
	if s.Resolved {
		return false
	}
	s.Resolved = true
	s.Queue = []Message{}
	s.WakeAt, s.WakeNote = time.Time{}, ""
	return true
}

// Reopen brings back the session without changing its conversation.
func (s *Session) Reopen() bool {
	if !s.Resolved {
		return false
	}
	s.Resolved = false
	s.AgentTurns = 0
	return true
}

// AcceptMessage checks the sender and reports whether their message reopened
// the session. The caller queues the message after this check.
func (s *Session) AcceptMessage(from string) (reopened bool, err error) {
	if from == s.Name {
		return false, errors.New("a session cannot message itself")
	}
	if host := s.Location.Host; host != "" {
		return false, fmt.Errorf("%s ran on %s over ssh; neoharness runs sessions on this machine only, so open a new one", s.Name, host)
	}
	if from == protocol.User {
		return s.Reopen(), nil
	}
	if s.Resolved {
		return false, fmt.Errorf("session %q is resolved; only the person can reopen it", s.Name)
	}
	return false, nil
}

// News is what a session kept before the journal. The server only reads it, to move it to the journal.
type News struct {
	Recap     bool     `json:"recap,omitempty"`
	Done      []string `json:"done,omitempty"`
	Artifacts []string `json:"artifacts,omitempty"`
	Reply     string   `json:"reply,omitempty"`
	Failed    bool     `json:"failed,omitempty"`
}
