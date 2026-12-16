package api

import "net/http"

// NewAPI combines the work, observe, setup and settings handlers by routing by
// prefix: requests to /api/setup/* go to the setup handler, requests to
// /api/settings (and /api/instances) go to the settings handler, requests to
// /api/observe go to the observe handler, and all other /api/* requests go to
// the work handler.
func NewAPI(work, observe, setup, settings http.Handler) http.Handler {
	mux := http.NewServeMux()
	// Register more specific patterns first, so /api/setup/* routes to setup
	// and /api/settings (and /api/settings/reconcile) routes to settings
	// rather than to the work prefix.
	mux.Handle("/api/setup/", setup)
	mux.Handle("/api/settings", settings)
	// The trailing-slash form too: "Check now" lives under the collection, at
	// /api/settings/reconcile, and without this it would fall through to work.
	mux.Handle("/api/settings/", settings)
	// The configured Forgejo instances: served by the settings handler, at a
	// path of its own.
	mux.Handle("/api/instances", settings)
	// The observed groups: served by the observe handler, at a path of its own.
	mux.Handle("/api/observe", observe)
	// Then register the less specific pattern for all other /api/* requests
	mux.Handle("/api/", work)
	return mux
}
