package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRoutesAreTheRoutesTheHandlersRegister keeps Routes() honest: the parity test
// that every route has an MCP tool walks this list, and a list that forgot a
// registered route would pass that test while the route went without a tool.
//
// Each route is probed against every handler mux with a method that is registered
// nowhere: ServeMux answers a path it knows under another method with a 405 and a
// path it does not know with a 404, so a route must be served by exactly one
// handler and by that one only. No handler body runs — a method nobody registered
// never reaches one.
func TestRoutesAreTheRoutesTheHandlersRegister(t *testing.T) {
	handlers := map[string]http.Handler{
		"work":     NewWork(nil),
		"observe":  NewObserve(nil),
		"setup":    NewSetupService(nil, nil, nil, nil, SetupConfig{}).Handler(),
		"settings": NewSettingsService(nil, nil, nil).Handler(nil),
	}

	for _, route := range Routes() {
		path := fillPattern(route.Pattern)
		var servedBy []string
		for name, h := range handlers {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("BREW", path, nil))
			if rec.Code != http.StatusNotFound {
				servedBy = append(servedBy, name)
			}
		}
		if len(servedBy) != 1 {
			t.Errorf("route %s %s is served by %v, want exactly one handler", route.Method, path, servedBy)
		}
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
	path = strings.ReplaceAll(path, "{slug}", "s")
	return path
}

func methodOf(pattern string) string {
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		return pattern[:i]
	}
	return ""
}
