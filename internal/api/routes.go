package api

// Route is one route the API registers: the method and the ServeMux pattern of
// it, patterns spelled the way the handlers register them.
type Route struct {
	Method  string
	Pattern string
}

// Routes lists every route the API serves — the work reads, the observed-groups
// read and write, and the provisioning routes the observation-only plugin drops.
// It is the list the route→MCP-tool parity test walks: every API route has an MCP
// tool, and a route that is not here is a route that cannot fail that check by
// accident of being forgotten.
//
// The provisioning routes (setup, settings, instances) are listed because they
// are still served; the plugin deletes them, with their tools, when the
// observation-only cutover lands.
func Routes() []Route {
	return []Route{
		// The work reads.
		{Method: "GET", Pattern: "GET /api/now"},
		{Method: "GET", Pattern: "GET /api/work"},
		{Method: "GET", Pattern: "GET /api/work/{owner}/{repo}/{number}"},
		{Method: "GET", Pattern: "GET /api/agents/{name}/work"},
		{Method: "GET", Pattern: "GET /api/invocations/{id}/work"},

		// The observed groups.
		{Method: "GET", Pattern: "GET /api/observe"},
		{Method: "PUT", Pattern: "PUT /api/observe"},

		// The provisioning routes, until they are deleted.
		{Method: "GET", Pattern: "GET /api/setup/installs"},
		{Method: "GET", Pattern: "GET /api/setup/options"},
		{Method: "POST", Pattern: "POST /api/setup/plan"},
		{Method: "POST", Pattern: "POST /api/setup/apply"},
		{Method: "GET", Pattern: "GET /api/setup/installs/{slug}/deliveries"},
		{Method: "POST", Pattern: "POST /api/setup/installs/{slug}/repair-connection"},
		{Method: "POST", Pattern: "POST /api/setup/installs/{slug}/remove"},
		{Method: "POST", Pattern: "POST /api/setup/orphans/{slug}/plan"},
		{Method: "POST", Pattern: "POST /api/setup/orphans/{slug}/delete"},
		{Method: "GET", Pattern: "GET /api/settings"},
		{Method: "PUT", Pattern: "PUT /api/settings"},
		{Method: "GET", Pattern: "GET /api/instances"},
		{Method: "PUT", Pattern: "PUT /api/instances"},
		{Method: "POST", Pattern: "POST /api/settings/reconcile"},
	}
}
