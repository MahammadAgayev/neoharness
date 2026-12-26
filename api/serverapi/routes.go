package serverapi

import (
	"net/url"
	"strings"
)

// Route is one call of the local API: its method and its path pattern, in
// the server mux's form, {p} a project and {t} a session. The server serves
// exactly Routes and the client calls them, so a path is written once.
type Route struct {
	Method, Pattern string
}

// Mux is the route as http.ServeMux reads it.
func (r Route) Mux() string { return r.Method + " " + r.Pattern }

// Path fills the route's {names} with vals, in order, escaped.
func (r Route) Path(vals ...string) string {
	var b strings.Builder
	rest := r.Pattern
	for _, v := range vals {
		i := strings.IndexByte(rest, '{')
		j := strings.IndexByte(rest, '}')
		if i < 0 || j < i {
			break
		}
		b.WriteString(rest[:i])
		b.WriteString(url.PathEscape(v))
		rest = rest[j+1:]
	}
	b.WriteString(rest)
	return b.String()
}

// The routes. The wire still says hub for the server and threads for
// sessions, so old clients and servers keep working.
var (
	RouteActions       = Route{"GET", "/actions"}
	RouteDo            = Route{"POST", "/actions/do"}
	RouteInfo          = Route{"GET", "/hub"}
	RouteStopServer    = Route{"POST", "/hub/stop"}
	RouteWorkspaces    = Route{"GET", "/workspaces"}
	RouteOpenFolder    = Route{"POST", "/open"}
	RouteCoordinator   = Route{"POST", "/workspaces/{p}/coordinator"}
	RouteSetLocal      = Route{"PUT", "/workspaces/{p}/local"}
	RouteArtifacts     = Route{"GET", "/workspaces/{p}/artifacts"}
	RouteArtifact      = Route{"GET", "/workspaces/{p}/artifacts/{a}"}
	RouteEditArtifact  = Route{"PUT", "/workspaces/{p}/artifacts/{a}"}
	RouteMergeArtifact = Route{"POST", "/workspaces/{p}/artifacts/{a}/merge"}
	RouteSessions      = Route{"GET", "/workspaces/{p}/threads"}
	RouteOpenSession   = Route{"POST", "/workspaces/{p}/threads"}
	RouteEvents        = Route{"GET", "/workspaces/{p}/threads/{t}/events"}
	RouteTool          = Route{"GET", "/workspaces/{p}/threads/{t}/tools/{id}"}
	RouteCompletions   = Route{"GET", "/workspaces/{p}/threads/{t}/completions"}
	RouteCost          = Route{"GET", "/cost"}
	RouteChoices       = Route{"GET", "/workspaces/{p}/threads/{t}/choices"}
	RouteSend          = Route{"POST", "/workspaces/{p}/threads/{t}/messages"}
	RouteStop          = Route{"POST", "/workspaces/{p}/threads/{t}/stop"}
	RouteTakeBack      = Route{"POST", "/workspaces/{p}/threads/{t}/takeback"}
	RouteUnqueue       = Route{"DELETE", "/workspaces/{p}/threads/{t}/queue"}
	RouteResolve       = Route{"POST", "/workspaces/{p}/threads/{t}/resolve"}
	RouteDelete        = Route{"DELETE", "/workspaces/{p}/threads/{t}"}
	RouteReopen        = Route{"POST", "/workspaces/{p}/threads/{t}/reopen"}
	RouteAnswer        = Route{"POST", "/workspaces/{p}/threads/{t}/answer"}
	RouteWaits         = Route{"GET", "/waits"}
	RouteDismiss       = Route{"DELETE", "/workspaces/{p}/threads/{t}/waits/{id}"}
	RouteUpdates       = Route{"GET", "/updates"}
)

// Routes are every route, for the server to check it serves each.
var Routes = []Route{
	RouteActions, RouteDo, RouteInfo, RouteStopServer, RouteWorkspaces, RouteOpenFolder,
	RouteCoordinator, RouteSetLocal, RouteArtifacts, RouteArtifact, RouteEditArtifact,
	RouteMergeArtifact, RouteSessions, RouteOpenSession, RouteEvents, RouteTool,
	RouteCompletions, RouteCost, RouteChoices, RouteSend, RouteStop, RouteTakeBack,
	RouteUnqueue, RouteResolve, RouteDelete, RouteReopen, RouteAnswer, RouteWaits,
	RouteDismiss, RouteUpdates,
}
