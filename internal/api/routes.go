package api

import "net/http"

// Route is one route the API serves: the method and the ServeMux pattern of it,
// patterns spelled the way the mux registers them, and the handler that serves
// it. Routes() is the single source of the API's surface: NewAPI registers
// exactly what it lists, and the route→MCP-tool parity test walks the same list,
// so a route the mux serves that is not here cannot happen.
type Route struct {
	Method  string
	Pattern string
	Handler http.Handler
}

// Routes lists every route the API serves — the five work reads and the
// observed-groups read and write, seven in all. It is the list the API mux is
// built from and the list the route→MCP-tool parity test walks: every API route
// has an MCP tool, and a route that is not here is a route that cannot fail that
// check by accident of being forgotten.
//
// The services may be nil — a test of the list itself never runs a handler — so
// the handlers are closures over them and only fail when they are served.
func Routes(work *WorkService, observe *ObserveService) []Route {
	return []Route{
		// The work reads.
		{Method: "GET", Pattern: "GET /api/now", Handler: nowHandler(work)},
		{Method: "GET", Pattern: "GET /api/work", Handler: workHandler(work)},
		{Method: "GET", Pattern: "GET /api/work/{owner}/{repo}/{number}", Handler: itemHandler(work)},
		{Method: "GET", Pattern: "GET /api/agents/{name}/work", Handler: agentWorkHandler(work)},
		{Method: "GET", Pattern: "GET /api/invocations/{id}/work", Handler: invocationWorkHandler(work)},

		// The observed groups.
		{Method: "GET", Pattern: "GET /api/observe", Handler: observeGetHandler(observe)},
		{Method: "PUT", Pattern: "PUT /api/observe", Handler: observePutHandler(observe)},
	}
}
