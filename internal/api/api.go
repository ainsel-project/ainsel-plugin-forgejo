package api

import "net/http"

// NewAPI builds the API mux: it registers exactly the routes Routes() lists,
// each with the handler that route carries. Nothing else is served under
// /api/ — a path Routes() does not name is a 404, which is what keeps the
// provisioning-era paths gone — so the list the mux is built from, the list the
// parity test walks and the surface the plugin serves are one and the same.
func NewAPI(work *WorkService, observe *ObserveService) http.Handler {
	mux := http.NewServeMux()
	for _, route := range Routes(work, observe) {
		mux.Handle(route.Pattern, route.Handler)
	}
	return mux
}
