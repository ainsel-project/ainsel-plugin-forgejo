package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
)

// routeTools is the route→tool table the AInsel design decision ("every API route
// has an MCP tool", dpinsel 2026-12-16) is written as: each API route and the tool
// that answers with the same parameters and the same answer. A route missing from
// it fails TestEveryRouteHasAnMCPTool.
var routeTools = map[string]string{
	"GET /api/now":                          "list_now",
	"GET /api/work":                         "list_work",
	"GET /api/work/{owner}/{repo}/{number}": "get_work_item",
	"GET /api/agents/{name}/work":           "get_agent_work",
	"GET /api/invocations/{id}/work":        "get_invocation_work",
	"GET /api/observe":                      "observe_get",
	"PUT /api/observe":                      "observe_update",
	"GET /api/setup/options":                "setup_options",
	"POST /api/setup/plan":                  "setup_plan",
	"POST /api/setup/apply":                 "setup_apply",
	"POST /api/setup/orphans/{slug}/plan":   "setup_orphans_plan",
	"POST /api/setup/orphans/{slug}/delete": "setup_orphans_remove",
	"GET /api/settings":                     "settings_get",
	"PUT /api/settings":                     "settings_update",
	"POST /api/settings/reconcile":          "settings_reconcile",
	"GET /api/instances":                    "instances_get",
	"PUT /api/instances":                    "instances_update",
}

// routesPendingRemoval are the provisioning routes that have no tool and are being
// deleted along with the provisioning they provision — the observation-only
// cutover removes them from the API in the same change that removes this list.
var routesPendingRemoval = map[string]bool{
	"GET /api/setup/installs":                           true,
	"GET /api/setup/installs/{slug}/deliveries":         true,
	"POST /api/setup/installs/{slug}/repair-connection": true,
	"POST /api/setup/installs/{slug}/remove":            true,
}

// TestEveryRouteHasAnMCPTool walks the API router's registered routes — the list
// internal/api publishes, and its own test holds it to the muxes that serve them —
// and fails for any route that is neither in the route→tool table nor marked for
// removal. The table's other direction is checked too: a tool it names must be one
// the endpoint registers.
func TestEveryRouteHasAnMCPTool(t *testing.T) {
	registered := map[string]bool{}
	s := buildServer("0.1.0", nil, nil, nil, nil)
	for name := range s.ListTools() {
		registered[name] = true
	}

	for _, route := range api.Routes() {
		key := route.Pattern
		tool, ok := routeTools[key]
		switch {
		case ok && tool != "":
			if !registered[tool] {
				t.Errorf("route %s maps to tool %q, but the endpoint does not register it", key, tool)
			}
		case routesPendingRemoval[key]:
			// Provisioning, being deleted: not a route the observation-only
			// plugin keeps, and so not one that needs a tool.
		default:
			t.Errorf("route %s has no MCP tool: every API route has one (AInsel design decision)", key)
		}
	}

	// The seven tools of the kept routes are all registered.
	for _, tool := range []string{"list_now", "list_work", "get_work_item", "get_agent_work", "get_invocation_work", "observe_get", "observe_update"} {
		if !registered[tool] {
			t.Errorf("tool %q is not registered, but its route is kept", tool)
		}
	}
}

// observeCallers builds the header a hub-proxied tool call arrives with for the
// given caller body: the caller's context, plus the credential the hub minted.
func observeCallers(t *testing.T, callerBody string) http.Header {
	t.Helper()
	header := callerHeader(t, callerBody)
	header.Set("X-Ainsel-Credential", credential)
	return header
}

// callToolWith is callTool with a caller of the test's own: a tool call the hub
// forwarded carries the caller's context and the credential it minted, and a
// call without one is refused before the tool runs. The tool's JSON answer is
// decoded into v; a tool-level failure fails the test rather than decoding.
func callToolWith(t *testing.T, url string, header http.Header, name string, args map[string]any, v any) {
	t.Helper()
	got := callTool(t, url, header, name, args)
	if got.IsError {
		t.Fatalf("tools/call %s: tool failed: %s", name, got.Text)
	}
	if err := json.Unmarshal([]byte(got.Text), v); err != nil {
		t.Fatalf("tools/call %s: decode tool answer %q: %v", name, got.Text, err)
	}
}

const (
	adminCallerBody = `{"pluginId":"forgejo","kind":"user","sub":"00u1","username":"alice","isAdmin":true}`
	plainCallerBody = `{"pluginId":"forgejo","kind":"user","sub":"00u2","username":"bob"}`
)

// TestObserveToolsMatchTheRoute is the parity of the observed-groups tools with
// their routes: observe_get answers the store's list, observe_update refuses a
// non-admin exactly as the route does (review finding 6), and the admin's write
// lands and reads back on the next call.
func TestObserveToolsMatchTheRoute(t *testing.T) {
	srv := httptest.NewServer(NewHandler("0.1.0", testService(t), testObserveService(t), testSetupService(t), testSettingsService(t)))
	t.Cleanup(srv.Close)
	url := srv.URL

	var got struct {
		Groups []string `json:"groups"`
	}
	admin := observeCallers(t, adminCallerBody)

	// observe_get answers the empty list, as the route does.
	callToolWith(t, url, admin, "observe_get", nil, &got)
	if len(got.Groups) != 0 {
		t.Errorf("observe_get groups = %v, want none yet", got.Groups)
	}

	// A non-admin write is refused with the route's own words, and stores nothing.
	refused := callTool(t, url, observeCallers(t, plainCallerBody), "observe_update", map[string]any{"groups": []any{"g-1"}})
	if !refused.IsError || !strings.Contains(refused.Text, "admin only") {
		t.Errorf("non-admin write answered %+v, want the route's refusal", refused)
	}
	callToolWith(t, url, admin, "observe_get", nil, &got)
	if len(got.Groups) != 0 {
		t.Errorf("a refused write stored %v, want nothing stored", got.Groups)
	}

	// The admin write lands, and the very next read answers with it.
	callToolWith(t, url, admin, "observe_update", map[string]any{"groups": []any{"g-1"}}, &got)
	if len(got.Groups) != 1 || got.Groups[0] != "g-1" {
		t.Errorf("observe_update answer = %v, want [g-1]", got.Groups)
	}
	callToolWith(t, url, admin, "observe_get", nil, &got)
	if len(got.Groups) != 1 || got.Groups[0] != "g-1" {
		t.Errorf("observe_get after the write = %v, want [g-1]", got.Groups)
	}
}

// TestMCPListNowMatchesTheRoute is the now tool's parity: the runs that have not
// finished, with their pages, over the same service the route reads.
func TestMCPListNowMatchesTheRoute(t *testing.T) {
	srv := httptest.NewServer(NewHandler("0.1.0", testService(t), testObserveService(t), testSetupService(t), testSettingsService(t)))
	t.Cleanup(srv.Close)

	var got struct {
		Runs []struct {
			ID      string   `json:"id"`
			Agent   string   `json:"agent"`
			Role    string   `json:"role"`
			Status  string   `json:"status"`
			URL     string   `json:"url"`
			CostUSD *float64 `json:"costUsd"`
		} `json:"runs"`
		Reason string `json:"reason"`
	}
	callToolWith(t, srv.URL, observeCallers(t, plainCallerBody), "list_now", nil, &got)
	if len(got.Runs) == 0 {
		t.Fatal("list_now answered no runs, want the fixture's unfinished ones")
	}
	for _, run := range got.Runs {
		if run.URL == "" {
			t.Errorf("run %s has no page on the forge", run.ID)
		}
	}
}
