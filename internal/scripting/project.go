package scripting

import (
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func (a *API) projectActions() []action {
	return []action{
		{protocol.Action{Name: "project.list", Title: "every project"}, func(Ctx, map[string]any) (any, error) {
			return a.h.Workspaces(), nil
		}},
		{protocol.Action{Name: "project.cost", Title: "what a project cost, or every project", Args: with(inProject, "all", "boolean?")}, func(c Ctx, args map[string]any) (any, error) {
			if all, _ := args["all"].(bool); all {
				return a.h.Cost("")
			}
			p, _, err := where(a.h, c, args)
			if err != nil {
				return nil, err
			}
			return a.h.Cost(p)
		}},
	}
}
