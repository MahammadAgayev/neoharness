// Package apiserver serves the server's local API over a unix socket. It is the
// server half of serverapi and holds no logic of its own: every route is one server
// call, or one call to the process that runs the server.
package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
	"github.com/MahammadAgayev/neoharness/server"
	"github.com/MahammadAgayev/neoharness/server/script"
)

// Actions runs the actions of init.lua and the built-in ones.
type Actions interface {
	Actions() []model.Action
	Call(c script.Ctx, name string, args map[string]any) (any, error)
}

// Handler routes the API. stop asks the process that runs the server to stop
// it; it must not wait for that, because the stop waits for this request.
func Handler(h *server.Server, info serverapi.Info, stop func(), acts Actions) http.Handler {
	mux, served := http.NewServeMux(), map[serverapi.Route]bool{}
	handle := func(r serverapi.Route, fn http.HandlerFunc) {
		served[r] = true
		mux.HandleFunc(r.Mux(), fn)
	}

	handle(serverapi.RouteActions, func(w http.ResponseWriter, r *http.Request) {
		reply(w, acts.Actions(), nil)
	})
	handle(serverapi.RoutePlugins, func(w http.ResponseWriter, r *http.Request) {
		reply(w, h.PluginUI(), nil)
	})
	handle(serverapi.RouteReload, func(w http.ResponseWriter, r *http.Request) {
		reload, ok := acts.(interface{ Reload() error })
		if !ok {
			reply(w, nil, errors.New("this server cannot reload Lua"))
			return
		}
		reply(w, nil, reload.Reload())
	})
	handle(serverapi.RouteDo, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.Call
		if !decode(w, r, &in) {
			return
		}
		out, err := acts.Call(script.Ctx{Project: in.Project, Session: in.Session, Kind: in.Kind, UI: in.UI, Request: r.Context()}, in.Name, in.Args)
		if out == nil && in.Kind != "" {
			out = json.RawMessage("null")
		}
		reply(w, out, err)
	})

	handle(serverapi.RouteInfo, func(w http.ResponseWriter, r *http.Request) {
		reply(w, info, nil)
	})
	handle(serverapi.RouteStopServer, func(w http.ResponseWriter, r *http.Request) {
		stop()
		reply(w, nil, nil)
	})

	handle(serverapi.RouteWorkspaces, func(w http.ResponseWriter, r *http.Request) {
		reply(w, h.Workspaces(), nil)
	})
	handle(serverapi.RouteOpenFolder, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.Folder
		if !decode(w, r, &in) {
			return
		}
		v, err := h.OpenFolder(in.Dir)
		reply(w, v, err)
	})
	handle(serverapi.RouteCoordinator, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.OpenCoordinator(r.PathValue("p")))
	})
	handle(serverapi.RouteSetLocal, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.Local
		if !decode(w, r, &in) {
			return
		}
		reply(w, nil, h.SetLocal(r.PathValue("p"), in.Option, in.Agent))
	})
	handle(serverapi.RouteArtifacts, func(w http.ResponseWriter, r *http.Request) {
		as, err := h.Artifacts(r.PathValue("p"))
		reply(w, as, err)
	})
	handle(serverapi.RouteArtifact, func(w http.ResponseWriter, r *http.Request) {
		a, text, err := h.ReadArtifact(r.PathValue("p"), r.PathValue("a"))
		reply(w, serverapi.ArtifactText{Artifact: a, Text: text}, err)
	})
	handle(serverapi.RouteEditArtifact, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.ArtifactEdit
		if !decode(w, r, &in) {
			return
		}
		a, text, err := h.EditArtifact(r.PathValue("p"), r.PathValue("a"), in.Text, in.BaseText, in.Base, in.Force)
		reply(w, serverapi.ArtifactText{Artifact: a, Text: text}, err)
	})
	handle(serverapi.RouteMergeArtifact, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.ArtifactEdit
		if !decode(w, r, &in) {
			return
		}
		m, err := h.MergeArtifact(r.PathValue("p"), r.PathValue("a"), in.Text, in.BaseText, in.Base)
		reply(w, m, err)
	})
	handle(serverapi.RouteSessions, func(w http.ResponseWriter, r *http.Request) {
		vs, err := h.Sessions(r.PathValue("p"))
		reply(w, vs, err)
	})
	handle(serverapi.RouteOpenSession, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.NewSession
		if !decode(w, r, &in) {
			return
		}
		reply(w, nil, h.OpenSession(r.PathValue("p"), model.User, in.Name, in.Brief))
	})
	handle(serverapi.RouteEvents, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("tail"))
		evs, err := h.Events(r.PathValue("p"), r.PathValue("s"), n)
		if evs == nil {
			evs = []model.Event{}
		}
		reply(w, evs, err)
	})
	handle(serverapi.RouteTool, func(w http.ResponseWriter, r *http.Request) {
		res, err := h.Tool(r.PathValue("p"), r.PathValue("s"), r.PathValue("id"))
		reply(w, res, err)
	})
	handle(serverapi.RouteCompletions, func(w http.ResponseWriter, r *http.Request) {
		c, err := h.Completions(r.PathValue("p"), r.PathValue("s"), r.URL.Query().Get("q"))
		reply(w, c, err)
	})
	handle(serverapi.RouteCost, func(w http.ResponseWriter, r *http.Request) {
		sp, err := h.Cost(r.URL.Query().Get("workspace"))
		reply(w, sp, err)
	})
	handle(serverapi.RouteChoices, func(w http.ResponseWriter, r *http.Request) {
		c, err := h.Choices(r.PathValue("p"), r.PathValue("s"))
		reply(w, c, err)
	})
	handle(serverapi.RouteSend, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.Message
		if !decode(w, r, &in) {
			return
		}
		if in.Now {
			reply(w, nil, h.SendNow(r.PathValue("p"), r.PathValue("s"), in.Text, in.Images...))
			return
		}
		if in.Terminal {
			command, err := h.SendFromTerminal(r.PathValue("p"), r.PathValue("s"), in.Text, in.Images...)
			reply(w, command, err)
			return
		}
		reply(w, nil, h.Send(r.PathValue("p"), model.User, r.PathValue("s"), in.Text, in.Images...))
	})
	handle(serverapi.RouteStop, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.Stop(r.PathValue("p"), r.PathValue("s")))
	})
	handle(serverapi.RouteTakeBack, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.TakeBack(r.PathValue("p"), r.PathValue("s")))
	})
	handle(serverapi.RouteUnqueue, func(w http.ResponseWriter, r *http.Request) {
		at, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("at"))
		if err != nil {
			reply(w, nil, fmt.Errorf("at: %w", err))
			return
		}
		reply(w, nil, h.Unqueue(r.PathValue("p"), r.PathValue("s"), at))
	})
	handle(serverapi.RouteResolve, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.Resolve(r.PathValue("p"), model.User, r.PathValue("s")))
	})
	handle(serverapi.RouteDelete, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.Delete(r.PathValue("p"), r.PathValue("s")))
	})
	handle(serverapi.RouteReopen, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.Reopen(r.PathValue("p"), r.PathValue("s")))
	})
	handle(serverapi.RouteAnswer, func(w http.ResponseWriter, r *http.Request) {
		var in serverapi.Answer
		if !decode(w, r, &in) {
			return
		}
		reply(w, nil, h.Answer(r.PathValue("p"), r.PathValue("s"), in.ID, in.Decision, in.Message))
	})
	handle(serverapi.RouteWaits, func(w http.ResponseWriter, r *http.Request) {
		reply(w, h.Waits(), nil)
	})
	handle(serverapi.RouteDismiss, func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, h.Dismiss(r.PathValue("p"), r.PathValue("s"), r.PathValue("id")))
	})
	handle(serverapi.RouteUpdates, func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		ch, stop := h.Subscribe()
		defer stop()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		for {
			select {
			case u, ok := <-ch:
				if !ok {
					return
				}
				if u.Kind == model.UpdatePluginEvent {
					continue
				}
				data, _ := json.Marshal(u)
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
				if u.Kind == model.UpdateStopped {
					return
				}
			case <-r.Context().Done():
				return
			}
		}
	})
	// The client calls exactly serverapi.Routes; a route left out of either
	// side fails the first test that builds this handler.
	for _, r := range serverapi.Routes {
		if !served[r] {
			panic("apiserver: no handler for " + r.Mux())
		}
	}
	if len(served) != len(serverapi.Routes) {
		panic("apiserver: a handler for a route not in serverapi.Routes")
	}
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		reply(w, nil, fmt.Errorf("bad request: %w", err))
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		e, status := serverapi.Error{Error: err.Error()}, http.StatusBadRequest
		if errors.Is(err, model.ErrNotFound) {
			e.Code, status = serverapi.CodeNotFound, http.StatusNotFound
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(e)
		return
	}
	if v == nil {
		v = struct{}{}
	}
	_ = json.NewEncoder(w).Encode(v)
}
