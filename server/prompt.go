package server

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/agent"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// agentOf names the agent of the session's role: the workspace's choice, then
// the config's. Sessions that have none of their own run the coordinator's.
// A name that is no longer in the config does not count.
func (h *Server) agentOf(ws *space, t *workspace.Session) string {
	names := []string{ws.p.Coordinator, h.cfg.Coordinator}
	if t.Role != model.RoleCoordinator {
		names = []string{ws.p.Sessions, h.cfg.Sessions, ws.p.Coordinator, h.cfg.Coordinator}
	}
	for _, n := range names {
		if _, ok := h.cfg.Agents[n]; ok {
			return n
		}
	}
	return ""
}

func (h *Server) defaults(ws *space, t *workspace.Session) Defaults {
	return h.cfg.Agents[h.agentOf(ws, t)]
}

func (h *Server) systemPrompt(ws *space, th *session) string {
	in := prompts.SessionInput{Workspace: ws.p.Name, Name: th.t.Name, Location: th.t.Location.String(), Todos: !h.cfg.NoTodos}
	_, in.Coordinator = ws.sessions[model.Coordinator]
	base := prompts.Session(in)
	if th.t.Role == model.RoleCoordinator {
		base = prompts.Coordinator(in)
	}
	if extra := h.pluginPrompts[th.t.Role]; len(extra) > 0 {
		return base + "\n\n" + strings.Join(extra, "\n\n")
	}
	return base
}

func (h *Server) SetPluginPrompts(prompts map[model.Role][]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pluginPrompts = prompts
}

// compose turns a batch of queued messages into one prompt. Messages from
// anyone but the user are labelled, so the agent knows who to answer. An
// `@name` of a session gets a note that says how to read it, not the session's
// history: the agent decides how much of it it needs.
func compose(batch []workspace.Message, sessions map[string]*session, coordinator bool) string {
	parts := make([]string, 0, len(batch))
	var named []string
	images := 0
	for _, m := range batch {
		if m.From == model.User {
			parts = append(parts, renumber(m.Text, len(m.Images), images))
			images += len(m.Images)
		} else {
			parts = append(parts, "Message from "+m.From+":\n"+m.Text)
		}
		for _, w := range strings.Fields(m.Text) {
			// `@api,` at the end of a clause still names api; `@api.go` is a
			// file, because the whole word must be a session name.
			n, ok := strings.CutPrefix(strings.TrimRight(w, ".,;:!?)"), "@")
			if _, session := sessions[n]; ok && session && !slices.Contains(named, n) {
				named = append(named, n)
			}
		}
	}
	prompt := strings.Join(parts, "\n\n---\n\n")
	how := "Read its transcript with read_session if you need it."
	if coordinator {
		how = "Ask it with send_message if the board is not enough."
	}
	for _, n := range named {
		prompt += "\n\n@" + n + " is the session " + n + " in this workspace. " + how
	}
	return prompt
}

// renumber moves a message's image tokens up by offset, the images of the
// turn's messages before it. From the last down, so no token is moved twice.
func renumber(text string, n, offset int) string {
	if offset == 0 {
		return text
	}
	for i := n; i >= 1; i-- {
		text = strings.ReplaceAll(text, model.ImageToken(i), model.ImageToken(i+offset))
	}
	return text
}

// images reads the batch's images for the agent, in order. One that cannot
// be read is left out; its token still says the person sent it.
func (h *Server) images(ws *space, th *session, batch []workspace.Message) []agent.Image {
	var out []agent.Image
	for _, m := range batch {
		for _, name := range m.Images {
			data, err := workspace.Image(ws.p.Name, th.t.Name, name)
			if err != nil {
				continue
			}
			if typ, err := model.ImageType(data); err == nil {
				out = append(out, agent.Image{Type: typ, Data: data})
			}
		}
	}
	return out
}

// board is every open session, for the start of a coordinator turn, so the
// coordinator manages without asking for the status. Each piece of news
// shows on one board: the board moves the coordinator's place in the news
// log past it. Callers hold h.mu.
func (h *Server) board(ws *space) string {
	var lines []string
	for _, n := range slices.Sorted(maps.Keys(ws.sessions)) {
		th := ws.sessions[n]
		if n == model.Coordinator || th.deleted || th.t.Resolved {
			continue
		}
		b := boardSession(th)
		b.News = newsOf(ws, n)
		lines = append(lines, prompts.BoardLine(b))
	}
	h.boardRead(ws)
	if len(lines) == 0 {
		return ""
	}
	return prompts.Board(lines)
}

// boardSession is a session as the board shows it, without its news, which
// each reader takes from the news log.
func boardSession(th *session) prompts.BoardSession {
	t := th.t
	b := prompts.BoardSession{Name: t.Name, State: string(th.state), Wait: boardWait(th), Recap: t.Recap, Failed: failure(th), Total: len(t.Todos)}
	if p := th.liveProgress(); p != nil {
		b.Progress = fmt.Sprintf("~%d%%", p.Percent)
	}
	for _, td := range t.Todos {
		switch td.State {
		case model.TodoDone:
			b.Done++
		case model.TodoActive:
			b.Now = td.Text
		}
	}
	return b
}

// boardWait is what a session waits for, in the order derive ranks it.
func boardWait(th *session) prompts.Wait {
	switch {
	case len(th.perms) > 0:
		p := th.perms[0].Permission
		return prompts.Wait{Permission: strings.TrimSuffix(p.Tool+": "+p.Detail, ": ")}
	}
	return prompts.Wait{Paused: th.f.hold != nil}
}

// --- state and updates ---
