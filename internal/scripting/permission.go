package scripting

import (
	"fmt"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

func (a *API) permissionActions() []action {
	return []action{
		{protocol.Action{Name: "permission.allow", Title: "allow what a session asks", Args: onSession}, a.answer(protocol.Allow)},
		{protocol.Action{Name: "permission.always", Title: "allow it always", Args: onSession}, a.answer(protocol.Always)},
		{protocol.Action{Name: "permission.deny", Title: "deny it, with a reason if given", Args: with(onSession, "reason", "string?")}, a.answer(protocol.Deny)},
	}
}

// answer gives d to the permission a session asks for.
func (a *API) answer(d protocol.Decision) func(Ctx, map[string]any) (any, error) {
	return a.session(func(p, s string, args map[string]any) (any, error) {
		vs, err := a.h.Sessions(p)
		if err != nil {
			return nil, err
		}
		for _, v := range vs {
			if v.Name == s && v.Permission != nil {
				return nil, a.h.Answer(p, s, v.Permission.ID, d, str(args, "reason"))
			}
		}
		return nil, fmt.Errorf("%s asks no permission", s)
	})
}
