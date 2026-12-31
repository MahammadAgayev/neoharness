package server

import (
	"context"
	"slices"
	"strings"

	"github.com/MahammadAgayev/neoharness/internal/server/agent"
	"github.com/MahammadAgayev/neoharness/internal/server/entities"
	"github.com/MahammadAgayev/neoharness/internal/server/prompts"
	"github.com/MahammadAgayev/neoharness/internal/server/store"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// agentOf names the agent the workspace's sessions run: its own choice, then
// the config's. A name that is no longer in the config does not count.
func (h *Server) agentOf(ws *space) string {
	for _, n := range []string{ws.p.Agent, h.cfg.Agent} {
		if _, ok := h.cfg.Agents[n]; ok {
			return n
		}
	}
	return ""
}

func (h *Server) defaults(ws *space) Defaults { return h.cfg.Agents[h.agentOf(ws)] }

func (h *Server) systemPrompt(ws *space, th *session) string {
	base := prompts.Session(prompts.SessionInput{Workspace: ws.p.Folder(), Name: th.t.Name, Location: th.t.Location.Dir})
	fill := strings.NewReplacer("{{data_dir}}", store.DataDir(ws.p.Name), "{{workspace}}", ws.p.Folder(), "{{name}}", th.t.Name)
	parts := []string{base}
	for _, text := range h.pluginPrompts {
		parts = append(parts, fill.Replace(text))
	}
	return strings.Join(parts, "\n\n")
}

func (h *Server) SetPluginPrompts(prompts []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pluginPrompts = prompts
}

// SetTurnContext installs the provider for notes added just before an agent
// runs. It is called with a deadline in the turn goroutine.
func (h *Server) SetTurnContext(read func(context.Context, protocol.PluginTarget) []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.turnContext = read
}

// compose turns a batch of queued messages into one prompt. Messages from
// anyone but the user are labelled, so the agent knows who to answer. An
// `@name` of a session gets a note that says how to read it, not the session's
// history: the agent decides how much of it it needs.
func compose(batch []entities.Message, sessions map[string]*session) string {
	parts := make([]string, 0, len(batch))
	var named []string
	images := 0
	for _, m := range batch {
		if m.From == protocol.User {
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
	for _, n := range named {
		prompt += "\n\n@" + n + " is the session " + n + " in this workspace. Read its transcript with read_session if you need it."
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
		text = strings.ReplaceAll(text, protocol.ImageToken(i), protocol.ImageToken(i+offset))
	}
	return text
}

// images reads the batch's images for the agent, in order. One that cannot
// be read is left out; its token still says the person sent it.
func (h *Server) images(ws *space, th *session, batch []entities.Message) []agent.Image {
	var out []agent.Image
	for _, m := range batch {
		for _, name := range m.Images {
			data, err := store.Image(ws.p.Name, th.t.Name, name)
			if err != nil {
				continue
			}
			if typ, err := protocol.ImageType(data); err == nil {
				out = append(out, agent.Image{Type: typ, Data: data})
			}
		}
	}
	return out
}
