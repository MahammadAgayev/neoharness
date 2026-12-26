package server

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MahammadAgayev/neoharness/api/md"
	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/server/prompts"
	"github.com/MahammadAgayev/neoharness/server/workspace"
)

// artifactLimit is the largest artifact, in bytes. It travels in one MCP call.
const artifactLimit = 1 << 20

// WriteArtifact creates or replaces a workspace's artifact. Its title is the
// first heading, else the name.
func (h *Server) WriteArtifact(workspaceName, by, name, text string) (model.Artifact, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, th, err := h.lookup(workspaceName, by)
	if err != nil {
		return model.Artifact{}, err
	}
	if err := model.ValidName(name); err != nil {
		return model.Artifact{}, err
	}
	if strings.TrimSpace(text) == "" {
		return model.Artifact{}, errors.New("the artifact is empty")
	}
	if len(text) > artifactLimit {
		return model.Artifact{}, fmt.Errorf("the artifact is %d KB; the limit is %d KB. Split it into several artifacts", len(text)>>10, artifactLimit>>10)
	}
	now := time.Now().UTC()
	a, old, err := workspace.Artifact(workspaceName, name)
	if errors.Is(err, os.ErrNotExist) {
		a = model.Artifact{Name: name, CreatedAt: now}
	} else if err != nil {
		return model.Artifact{}, err
	}
	// Writing over an edit the writer has not seen would drop it without
	// anyone knowing. The refusal carries the edit instead.
	if wt, ok := ws.sessions[a.Session]; ok {
		if e, unseen := wt.t.Edits[name]; unseen {
			delete(wt.t.Edits, name)
			h.changed(ws, wt)
			return model.Artifact{}, errors.New(editNote(name, e, old, a.Version) + "\n\nNothing was saved. Write the whole document again with their changes in it.")
		}
	}
	a.Title, a.Session, a.UpdatedAt, a.UserEdit = title(text, name), by, now, false
	a.Version++
	if err := workspace.SaveArtifact(workspaceName, a, text); err != nil {
		return model.Artifact{}, err
	}
	h.event(ws, th, model.Event{Kind: model.EventArtifact, Detail: name, Text: a.Title, Version: a.Version})
	h.publish(model.Update{Kind: model.UpdateArtifact, Workspace: workspaceName, Session: by, Artifact: &a})
	h.note(ws, th, model.JournalEntry{Kind: model.JournalArtifact, Text: name})
	h.changed(ws, th)
	return a, nil
}

// EditArtifact saves the person's edit of an artifact as a new version and
// returns the text saved. base and baseText are the version the edit started
// from: if the artifact moved on since, the edit is merged into it, or
// refused when both changed the same lines, unless force. The writer gets
// the diff with its next message; edits until then add up to one diff.
func (h *Server) EditArtifact(workspaceName, name, text, baseText string, base int, force bool) (model.Artifact, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return model.Artifact{}, "", err
	}
	a, old, err := workspace.Artifact(workspaceName, name)
	if errors.Is(err, os.ErrNotExist) {
		if base != 0 {
			return a, "", model.NotFound(fmt.Sprintf("no artifact %q in %s", name, workspaceName))
		}
		// From version 0 the person starts a document. A session holds it,
		// so its next turn reads it as the person's edit.
		if err := model.ValidName(name); err != nil {
			return a, "", err
		}
		a = model.Artifact{Name: name, Session: holder(ws), CreatedAt: time.Now().UTC()}
	} else if err != nil {
		return a, "", err
	}
	if strings.TrimSpace(text) == "" {
		return a, "", errors.New("the artifact is empty")
	}
	if len(text) > artifactLimit {
		return a, "", fmt.Errorf("the artifact is %d KB; the limit is %d KB", len(text)>>10, artifactLimit>>10)
	}
	if a.Version != base && !force {
		m := mergeBlocks(baseText, text, old)
		if !m.Clean {
			return a, "", fmt.Errorf("v%d changed the lines you edited · :w! saves over it, :e! takes it", a.Version)
		}
		text = m.Merged
	}
	if text == old {
		return a, text, nil
	}
	th, ok := ws.sessions[a.Session]
	if ok {
		if _, unseen := th.t.Edits[name]; !unseen {
			if th.t.Edits == nil {
				th.t.Edits = map[string]workspace.Edit{}
			}
			th.t.Edits[name] = workspace.Edit{Version: a.Version, Text: old}
		}
	}
	a.Title, a.UpdatedAt, a.UserEdit = title(text, name), time.Now().UTC(), true
	a.Version++
	if err := workspace.SaveArtifact(workspaceName, a, text); err != nil {
		return model.Artifact{}, "", err
	}
	if ok {
		h.event(ws, th, model.Event{Kind: model.EventArtifact, From: model.User, Detail: name, Text: a.Title, Version: a.Version})
		h.changed(ws, th)
	}
	h.publish(model.Update{Kind: model.UpdateArtifact, Workspace: workspaceName, Session: a.Session, Artifact: &a})
	return a, text, nil
}

// MergeArtifact is the merge an edit from version base would get on save,
// without the save, so a client can show the newer version inside an edit.
func (h *Server) MergeArtifact(workspaceName, name, text, baseText string, base int) (model.Merge, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.workspace(workspaceName); err != nil {
		return model.Merge{}, err
	}
	a, old, err := workspace.Artifact(workspaceName, name)
	if errors.Is(err, os.ErrNotExist) {
		return model.Merge{}, model.NotFound(fmt.Sprintf("no artifact %q in %s", name, workspaceName))
	} else if err != nil {
		return model.Merge{}, err
	}
	if a.Version == base {
		return model.Merge{Merged: text, Clean: true, Version: a.Version}, nil
	}
	m := mergeBlocks(baseText, text, old)
	m.Version = a.Version
	return m, nil
}

// editNotes tells a session what the person changed in the artifacts it
// wrote, one note each, and forgets the edits. Callers hold h.mu.
func (h *Server) editNotes(ws *space, t *workspace.Session) []string {
	var notes []string
	for _, name := range slices.Sorted(maps.Keys(t.Edits)) {
		a, text, err := workspace.Artifact(ws.p.Name, name)
		if err != nil || text == t.Edits[name].Text {
			continue
		}
		notes = append(notes, editNote(name, t.Edits[name], text, a.Version))
	}
	t.Edits = nil
	return notes
}

// editNote is the diff from what a session saw to the artifact now.
func editNote(name string, seen workspace.Edit, now string, version int) string {
	if seen.Version == 0 {
		if len(now) > diffLimit {
			now = ""
		}
		return prompts.ArtifactStarted(name, now)
	}
	diff, sections, added, removed := unifiedDiff(seen.Text, now)
	if len(diff) > diffLimit {
		diff = ""
	}
	return prompts.ArtifactEdited(name, seen.Version, version, diff, sections, added, removed)
}

// ReadArtifact returns an artifact and its text.
func (h *Server) ReadArtifact(workspaceName, name string) (model.Artifact, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.workspace(workspaceName); err != nil {
		return model.Artifact{}, "", err
	}
	a, text, err := workspace.Artifact(workspaceName, name)
	if errors.Is(err, os.ErrNotExist) {
		return a, "", model.NotFound(fmt.Sprintf("no artifact %q in %s", name, workspaceName))
	}
	return a, text, err
}

// ReadArtifactAs is read_artifact for a session. When the session wrote the
// artifact and the person edited it since, the text comes after the edit's
// diff, and the edit counts as seen: no note next turn, no refused write.
func (h *Server) ReadArtifactAs(workspaceName, by, name string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ws, err := h.workspace(workspaceName)
	if err != nil {
		return "", err
	}
	a, text, err := workspace.Artifact(workspaceName, name)
	if errors.Is(err, os.ErrNotExist) {
		return "", model.NotFound(fmt.Sprintf("no artifact %q in %s", name, workspaceName))
	} else if err != nil {
		return "", err
	}
	if th, ok := ws.sessions[by]; ok && a.Session == by {
		if e, unseen := th.t.Edits[name]; unseen {
			delete(th.t.Edits, name)
			h.changed(ws, th)
			return editNote(name, e, text, a.Version) + "\n\n---\n\n" + text, nil
		}
	}
	return text, nil
}

// Artifacts lists a workspace's artifacts, newest first.
func (h *Server) Artifacts(workspaceName string) ([]model.Artifact, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.workspace(workspaceName); err != nil {
		return nil, err
	}
	return workspace.Artifacts(workspaceName)
}

// title is a document's first heading, without its marks.
func title(text, fallback string) string {
	var code md.Fence
	for _, l := range strings.Split(text, "\n") {
		if code.Next(l) {
			continue
		}
		if level, t := md.Heading(l); level > 0 && t != "" {
			return t
		}
	}
	return fallback
}
