package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// Send queues a message for a session. from is model.User, the coordinator, or
// another session's name. A message from the user also answers any question the
// session asked and lifts a loop-guard pause. Only the user sends images.
func (h *Server) Send(workspaceName, from, to, text string, images ...[]byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.send(workspaceName, from, to, text, images)
	return err
}

// SendFromTerminal sends a chat message or returns a command that runs in the
// client terminal instead of in an agent turn.
func (h *Server) SendFromTerminal(workspaceName, to, text string, images ...[]byte) (model.TerminalCommand, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, to)
	if err != nil {
		return model.TerminalCommand{}, err
	}
	fields := strings.Fields(text)
	if len(fields) > 0 && strings.HasPrefix(fields[0], "/") && len(images) == 0 {
		name := fields[0][1:]
		if a, ok := h.cfg.Factory(h.agentOf(ws, th.t), ws.p, *th.t).(agent.TerminalCommander); ok && a.TerminalCommands()[name] != "" {
			switch {
			case th.t.Location.Host != "":
				return model.TerminalCommand{}, errors.New("this session ran on another host")
			case th.canStop() || len(th.t.Queue) > 0:
				return model.TerminalCommand{}, errors.New("wait for this session to finish before opening its terminal")
			}
			return model.TerminalCommand{Dir: th.t.Location.Dir, Args: a.OpenTerminalCommand(th.t.Conversation, strings.TrimSpace(text))}, nil
		}
	}
	_, err = h.send(workspaceName, model.User, to, text, images)
	return model.TerminalCommand{}, err
}

// SendNow sends a message from the user and stops the running turn, so the
// message starts the next turn at once. With no text, the messages already
// queued go now. Claude keeps the work of the stopped turn in its session.
func (h *Server) SendNow(workspaceName, to, text string, images ...[]byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var th *session
	var err error
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		var ws *space
		ws, th, err = h.lookup(workspaceName, to)
		if err == nil && len(th.t.Queue) == 0 {
			err = errors.New("nothing is queued")
		}
		// Stopped with messages queued: nothing runs, so they start now.
		if err == nil && th.f.hold != nil {
			h.note(ws, th, model.JournalEntry{Kind: model.JournalResumed})
			h.changed(ws, th)
			h.kick(ws, th)
			return nil
		}
	} else {
		th, err = h.send(workspaceName, model.User, to, text, images)
	}
	if err != nil {
		return err
	}
	if th.canStop() {
		th.interrupted = true
		th.run.interrupt()
	}
	return nil
}

// Stop stops a session's running turn. Messages Claude did not see yet are
// dropped, not sent again, and those queued behind it wait for the person.
func (h *Server) Stop(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	if !th.canStop() {
		return errors.New("nothing runs")
	}
	th.interrupted, th.dropped = true, true
	th.run.interrupt()
	return nil
}

// TakeBack stops the running turn and takes back the person's message it
// read, as Esc in Claude Code: the transcript drops it. An agent that began
// on it hears with the next message that it was taken back.
func (h *Server) TakeBack(workspaceName, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	i := th.takeBackAt()
	if i < 0 {
		return errors.New("no message of yours runs")
	}
	text := th.t.InFlight[i].Text
	h.event(ws, th, model.Event{Kind: model.EventTakeBack, Text: text})
	if th.started {
		// It goes before the next message, as `!` output does.
		th.t.Shell = append(th.t.Shell, prompts.TakenBack(text))
	}
	th.interrupted, th.dropped = true, true
	th.run.interrupt()
	return nil
}

// Unqueue takes back a queued message that no turn has read yet. at is when
// it was queued.
func (h *Server) Unqueue(workspaceName, name string, at time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(th.t.Queue, func(m workspace.Message) bool { return !m.Shown && m.At.Equal(at) })
	if i < 0 {
		return errors.New("that message is no longer queued")
	}
	th.t.Queue = slices.Delete(th.t.Queue, i, i+1)
	if len(th.t.Queue) == 0 && th.f.hold != nil {
		h.note(ws, th, model.JournalEntry{Kind: model.JournalResumed})
	}
	h.changed(ws, th)
	return nil
}

func (h *Server) send(workspaceName, from, to, text string, images [][]byte) (*session, error) {
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil, errors.New("empty message")
	}
	if err := checkImages(from, text, images); err != nil {
		return nil, err
	}
	ws, th, err := h.lookup(workspaceName, to)
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, errors.New("a session cannot message itself")
	}
	if host := th.t.Location.Host; host != "" {
		return nil, fmt.Errorf("%s ran on %s over ssh; neoharness runs sessions on this machine only, so open a new one", to, host)
	}
	if to == model.Coordinator && from != model.User {
		return nil, errors.New("sessions do not message the coordinator: its board shows your state and your recap; ask the person in your reply")
	}
	switch {
	case th.t.Resolved && from == model.User:
		// Writing to it says the person wants it back.
		h.reopen(ws, th, "")
	case th.t.Resolved && from == model.Coordinator:
		// The coordinator brings it back for more of the same work.
		h.reopen(ws, th, from)
		h.compactReopened(ws, th)
	case th.t.Resolved:
		return nil, fmt.Errorf("session %q is resolved; only the coordinator or the person can reopen it", to)
	}
	if from == model.User {
		if done, err := h.command(ws, th, text); done {
			return th, err
		}
	}
	var names []string
	for _, data := range images {
		name, err := workspace.SaveImage(ws.p.Name, th.t.Name, data)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	h.enqueue(ws, th, from, text, names...)
	return th, nil
}

func checkImages(from, text string, images [][]byte) error {
	switch {
	case len(images) == 0:
		return nil
	case from != model.User:
		return errors.New("only the person sends images")
	case len(images) > model.MaxImages:
		return fmt.Errorf("a message takes at most %d images", model.MaxImages)
	case strings.HasPrefix(strings.TrimSpace(text), "/"), strings.HasPrefix(strings.TrimSpace(text), "!"):
		return errors.New("images go with a message, not with a command")
	}
	for _, data := range images {
		if _, err := model.ImageType(data); err != nil {
			return err
		}
	}
	return nil
}

func (h *Server) enqueue(ws *space, th *session, from, text string, images ...string) {
	t := th.t
	m := workspace.Message{From: from, Text: text, At: time.Now().UTC(), Images: images}
	// The message goes into the transcript when its turn starts (kick), so
	// the transcript shows what the agent read in the order it read it.
	t.Queue = append(t.Queue, m)
	if from == model.User {
		t.AgentTurns = 0
		h.note(ws, th, model.JournalEntry{Kind: model.JournalWrote})
	}
	h.changed(ws, th)
	h.kick(ws, th)
}
