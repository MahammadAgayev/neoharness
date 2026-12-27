package tui

import (
	"context"

	"github.com/MahammadAgayev/neoharness/api/model"
)

type pluginTurn struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
}

// The key loop owns these scopes. Workers only use their contexts, so a
// blocked renderer cannot delay cancellation.
func (p *uiPlugins) trackTurn(view model.SessionView) {
	if p.turns[view.Name].id == view.Turn {
		return
	}
	p.endTurn(view.Name)
	if view.Turn != "" {
		ctx, cancel := context.WithCancel(p.ctx)
		p.turns[view.Name] = pluginTurn{view.Turn, ctx, cancel}
	}
}

func (p *uiPlugins) endTurn(session string) {
	if turn, ok := p.turns[session]; ok {
		turn.cancel()
		delete(p.turns, session)
	}
}
