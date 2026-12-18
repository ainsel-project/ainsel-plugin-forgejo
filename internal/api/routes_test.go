package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRoutesAreTheRoutesTheMuxRegisters keeps Routes() honest in both directions:
// Routes() is the single source the API mux is built from, so every route it lists
// is registered (a listed route the mux never saw would 404 while the list claims
// otherwise), and the mux has nothing it is not listed in (the provisioning probe
// below, and the parity test in internal/mcp, cover the other direction).
//
// Each listed route is probed with a method nobody registered: ServeMux answers a
// path it knows under another method with a 405 and a path it does not know with
// a 404, so a route that answers 405 is registered — no handler body runs, since
// a method nobody registered never reaches one.
func TestRoutesAreTheRoutesTheMuxRegisters(t *testing.T) {
	mux := NewAPI(nil, nil)

	for _, route := range Routes(nil, nil) {
		path := fillPattern(route.Pattern)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("BREW", path, nil))
		if rec.Code == http.StatusNotFound {
			t.Errorf("route %s %s is listed but the mux does not register it", route.Method, path)
		}
		if route.Handler == nil {
			t.Errorf("route %s %s carries no handler: Routes() must be the mux's single source", route.Method, path)
		}
	}
}

// TestProvisioningRoutesAreGone is the other direction: the API mux is built from
// Routes() alone, so a path the provisioning era served — one no Route lists — is
// a 404 now, not a leftover handler answering.
func TestProvisioningRoutesAreGone(t *testing.T) {
	mux := NewAPI(nil, nil)

	for _, path := range []string{
		"/api/setup/installs",
		"/api/settings",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s answered %d, want 404: the provisioning routes are gone", path, rec.Code)
		}
	}
}

// TestRoutesAreTheSevenKeptRoutes pins the list itself: five work reads plus the
// observed-groups read and write, and nothing else.
func TestRoutesAreTheSevenKeptRoutes(t *testing.T) {
	routes := Routes(nil, nil)
	if len(routes) != 7 {
		names := make([]string, 0, len(routes))
		for _, r := range routes {
			names = append(names, r.Pattern)
		}
		t.Fatalf("Routes() lists %d routes (%v), want the seven kept routes", len(routes), names)
	}
}

// fillPattern substitutes the route's path placeholders with values, so the probe
// is a concrete path a reader would recognise.
func fillPattern(pattern string) string {
	path := strings.TrimPrefix(pattern, methodOf(pattern)+" ")
	path = strings.ReplaceAll(path, "{owner}", "o")
	path = strings.ReplaceAll(path, "{repo}", "r")
	path = strings.ReplaceAll(path, "{number}", "1")
	path = strings.ReplaceAll(path, "{name}", "a")
	path = strings.ReplaceAll(path, "{id}", "x")
	return path
}

func methodOf(pattern string) string {
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		return pattern[:i]
	}
	return ""
}
