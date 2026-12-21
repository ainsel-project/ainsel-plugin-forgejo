package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
)

// hubRequest is one request the fake hub answered, kept so a test asserts on the call
// the plugin made rather than only on the answer it got.
type hubRequest struct {
	Method string
	Path   string
	Query  url.Values
	Auth   string
	Body   string
}

// hubServer is a hub that answers by route. A test says what each endpoint returns and
// the fake returns that; a request to a route the test never gave is an error, so a
// client that quietly asks a hub for something nobody expected it to ask cannot pass.
type hubServer struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	routes map[string]func(http.ResponseWriter, *http.Request, int)
	seen   []hubRequest
}

func newHubServer(t *testing.T) *hubServer {
	t.Helper()

	h := &hubServer{t: t, routes: map[string]func(http.ResponseWriter, *http.Request, int){}}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		if raw, err := io.ReadAll(r.Body); err == nil {
			body = string(raw)
		}

		key := r.Method + " " + r.URL.Path
		h.mu.Lock()
		h.seen = append(h.seen, hubRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(),
			Auth: r.Header.Get("Authorization"), Body: body,
		})
		n := 0
		for _, req := range h.seen {
			if req.Method+" "+req.Path == key {
				n++
			}
		}
		route := h.routes[key]
		h.mu.Unlock()

		if route == nil {
			h.t.Errorf("unexpected hub call: %s", key)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		route(w, r, n)
	}))
	t.Cleanup(h.srv.Close)

	// A hub a plugin talks to can mint the plugin's background credential, so the
	// fake answers it by default: a test that means a hub which refuses or is not
	// Ready yet replaces this route.
	h.route(http.MethodPost, credentialsPath, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(http.StatusOK)
		body := fmt.Sprintf(`{"token":"ainselp_bg","expiresAt":%q}`,
			time.Now().Add(5*time.Minute).Format(time.RFC3339))
		_, _ = w.Write([]byte(body))
	})
	return h
}

// route gives one endpoint an answer, told how many times it has been asked so a route
// can page or hand out a different token each time.
func (h *hubServer) route(method, path string, fn func(http.ResponseWriter, *http.Request, int)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.routes[method+" "+path] = fn
}

// reply answers an endpoint with a fixed status and body.
func (h *hubServer) reply(method, path string, status int, body string) {
	h.route(method, path, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func (h *hubServer) get(path, body string) {
	h.reply(http.MethodGet, path, http.StatusOK, body)
}

func (h *hubServer) post(path string, status int, body string) {
	h.reply(http.MethodPost, path, status, body)
}

// client builds the client under test against this hub.
func (h *hubServer) client() *HTTPClient {
	return NewHTTPClient(NewTransport(h.srv.URL))
}

// calls returns the requests that arrived for one method and path, in order.
func (h *hubServer) calls(method, path string) []hubRequest {
	h.mu.Lock()
	defer h.mu.Unlock()

	var out []hubRequest
	for _, req := range h.seen {
		if req.Method == method && req.Path == path {
			out = append(out, req)
		}
	}
	return out
}

// writePage answers with one page of the list envelope, for a route whose answer changes
// with how often it has been asked.
// pageOf is one page of the envelope every paginated hub list answers with, so a test
// writes a list without repeating the envelope's fields.
func pageOf(items string, totalPages int) string {
	return fmt.Sprintf(`{"items":%s,"total":0,"page":1,"pageSize":200,"totalPages":%d}`, items, totalPages)
}

// asOf is the RFC3339 moment a test's "now" stands at, formatted the way the hub formats
// its own expiries.
func asOf(t time.Time, d time.Duration) string {
	return t.Add(d).Format(time.RFC3339)
}

// TestNewHTTPClient checks the convention the rest of the package follows: no transport,
// because there was no HUB_URL, means no client.
func TestNewHTTPClient(t *testing.T) {
	if c := NewHTTPClient(nil); c != nil {
		t.Errorf("NewHTTPClient(nil) = %+v, want nil (hub calls disabled)", c)
	}
}

func TestBackgroundCredential(t *testing.T) {
	fixed := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

	h := newHubServer(t)
	h.route(http.MethodPost, credentialsPath, func(w http.ResponseWriter, r *http.Request, n int) {
		// The mint is answered on the strength of the pod's address. Nothing goes out
		// with it — and nothing comes back into a log.
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Errorf("mint sent Authorization %q, want none", auth)
		}
		w.WriteHeader(http.StatusOK)
		body := fmt.Sprintf(`{"token":"ainselp_bg%d","expiresAt":%q}`, n, asOf(fixed, 5*time.Minute))
		_, _ = w.Write([]byte(body))
	})
	h.get("/api/v1/agents", pageOf(`[]`, 1))

	clock := fixed
	c := h.client()
	c.now = func() time.Time { return clock }

	// The marker a webhook handler or poller puts on its context: this call has no
	// user behind it, so the plugin's own credential is the right one to send.
	ctx := WithBackground(context.Background())
	if _, err := c.ListAgents(ctx); err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if _, err := c.ListAgents(ctx); err != nil {
		t.Fatalf("ListAgents: %v", err)
	}

	calls := h.calls(http.MethodGet, "/api/v1/agents")
	if got, want := calls[0].Auth, "Bearer ainselp_bg1"; got != want {
		t.Errorf("first call Authorization = %q, want %q", got, want)
	}
	if got, want := calls[1].Auth, "Bearer ainselp_bg1"; got != want {
		t.Errorf("second call Authorization = %q, want the cached %q", got, want)
	}
	if n := len(h.calls(http.MethodPost, credentialsPath)); n != 1 {
		t.Errorf("minted %d credentials, want 1 (the first is still valid)", n)
	}

	// Inside the thirty-second margin the cached token is replaced rather than used,
	// so no call ever leaves with a credential about to be refused.
	clock = fixed.Add(4*time.Minute + 31*time.Second)
	if _, err := c.ListAgents(ctx); err != nil {
		t.Fatalf("ListAgents after the margin: %v", err)
	}

	calls = h.calls(http.MethodGet, "/api/v1/agents")
	if got, want := calls[2].Auth, "Bearer ainselp_bg2"; got != want {
		t.Errorf("third call Authorization = %q, want a freshly minted %q", got, want)
	}
	if n := len(h.calls(http.MethodPost, credentialsPath)); n != 2 {
		t.Errorf("minted %d credentials, want 2", n)
	}
}

// TestBackgroundCredentialRefused checks a hub that will not mint one — the plugin is not
// Ready, the pod's address is not one it verified: the call fails rather than going out
// with no credential and being refused for the wrong reason.
func TestBackgroundCredentialRefused(t *testing.T) {
	h := newHubServer(t)
	h.post(credentialsPath, http.StatusForbidden, `{"error":"forbidden"}`)

	c := h.client()
	_, err := c.ListAgents(WithBackground(context.Background()))
	if err == nil {
		t.Fatal("ListAgents succeeded with a hub that refused to mint a credential")
	}
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Errorf("error = %v, want it to carry the 403", err)
	}
	if len(h.calls(http.MethodGet, "/api/v1/agents")) != 0 {
		t.Error("the list was still asked for after the mint failed")
	}
}

// TestBackgroundCredentialFailureIsTyped is the classification the cutover depends on: a
// credentials endpoint that answers 404 — a hub still coming up after a rollout — is the
// endpoint's 404, not a resource's. It arrives as a *CredentialError carrying it, so a
// caller that reads a bare 404 as "the resource is gone" cannot mistake a mint failure for
// a deletion that finished.
func TestBackgroundCredentialFailureIsTyped(t *testing.T) {
	h := newHubServer(t)
	h.post(credentialsPath, http.StatusNotFound, `{"error":"no such plugin"}`)

	c := h.client()
	_, err := c.ListAgents(WithBackground(context.Background()))
	if err == nil {
		t.Fatal("ListAgents succeeded with a hub that has no credentials endpoint")
	}
	var ce *CredentialError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want it to be a *CredentialError", err)
	}
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Errorf("error = %v, want the 404 still readable off it", err)
	}
}

// TestRunsJoinsInvocationsEventsAndCost checks the assembly the work list is built from:
// the invocation for the run's identity and timing, the event for its subject, the token
// metrics for its cost — and only for the connectors the caller named.
func TestRunsJoinsInvocationsEventsAndCost(t *testing.T) {
	const (
		invocations = `{"invocations":[
			{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"e-1",
			 "startTime":"2026-10-22T10:00:00Z","endTime":"2026-10-22T10:02:00Z"},
			{"id":"inv-2","agentName":"reviewer","status":"success","connector":"c-other","eventId":"e-9",
			 "startTime":"2026-10-22T09:00:00Z","endTime":"2026-10-22T09:01:00Z"},
			{"id":"inv-3","agentName":"refiner","status":"running","connector":"c-1","eventId":"e-2",
			 "startTime":"2026-10-22T11:00:00Z"},
			{"id":"inv-4","agentName":"refiner","status":"success","connector":"c-1","eventId":"e-1",
			 "startTime":"2026-10-22T10:30:00Z","endTime":"2026-10-22T10:31:00Z"},
			{"id":"inv-5","agentName":"developer","status":"queued","connector":"c-1",
			 "startTime":"2026-10-22T11:30:00Z"}
		],"total":5,"page":1,"pageSize":200,"totalPages":1}`

		eventE1 = `{"id":"e-1","timestamp":"2026-10-22T10:00:00Z","connector":"c-1","status":"matched",
			"payload":{"repository":{"full_name":"acme/apps"},
				"issue":{"number":7,"title":"Add export","body":"please"}}}`

		// e-2 is past retention: the hub has the invocation and no longer has the event.
		eventE2 = `{"error":"event not found"}`

		costs = `{"range":"7d","rows":[
			{"event":"e-1","costUsd":0.25,"costReported":true},
			{"event":"e-1-nope","costUsd":9,"costReported":false}
		],"updatedAt":"2026-10-22T12:00:00Z"}`
	)

	h := newHubServer(t)
	h.get("/api/v1/invocations", invocations)
	h.get("/api/v1/events/e-1", eventE1)
	h.reply(http.MethodGet, "/api/v1/events/e-2", http.StatusNotFound, eventE2)
	h.get("/api/v1/observability/metrics/tokens/by-event", costs)

	c := h.client()
	since := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	runs, err := c.Runs(WithCredential(context.Background(), "ainselp_user"), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer", "refiner", "reviewer"}, Since: since, Costs: true,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}

	// inv-2 belongs to another connector, and so is not this forge's work.
	if len(runs) != 4 {
		t.Fatalf("got %d runs, want 4 (the c-1 ones): %+v", len(runs), runs)
	}

	first := runs[0]
	if first.ID != "inv-1" || first.Agent != "developer" || first.Status != "success" || first.Connector != "c-1" {
		t.Errorf("run 0 = %+v, want the inv-1 identity", first)
	}
	if want := time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC); !first.Start.Equal(want) {
		t.Errorf("run 0 start = %s, want %s", first.Start, want)
	}
	if first.End == nil || !first.End.Equal(time.Date(2026, 10, 22, 10, 2, 0, 0, time.UTC)) {
		t.Errorf("run 0 end = %v, want 10:02", first.End)
	}
	if first.Subject.Repo != "acme/apps" || first.Subject.Number != 7 || first.Subject.Kind != forge.KindIssue {
		t.Errorf("run 0 subject = %+v, want issue acme/apps#7", first.Subject)
	}
	if first.Subject.Title != "Add export" {
		t.Errorf("run 0 title = %q, want %q", first.Subject.Title, "Add export")
	}
	if first.CostUSD != 0.25 || !first.CostKnown {
		t.Errorf("run 0 cost = %v known=%v, want 0.25 known", first.CostUSD, first.CostKnown)
	}
	// The persona a run ran as is not on the invocation, and the plugin does not
	// invent one.
	if first.Role != "" {
		t.Errorf("run 0 role = %q, want empty", first.Role)
	}

	// Past retention: the hub has no payload for e-2, so nothing here can say what the
	// run was about — and there is no cost to claim for it either.
	if runs[1].ID != "inv-3" || runs[1].Subject.Repo != "" || runs[1].Subject.Number != 0 || runs[1].CostKnown {
		t.Errorf("run 1 = %+v, want a subject-less, cost-less run for an expired event", runs[1])
	}

	third := runs[2]
	if third.ID != "inv-4" {
		t.Fatalf("run 2 = %+v, want inv-4", third)
	}
	if third.CostUSD != 0.25 || !third.CostKnown {
		t.Errorf("run 2 cost = %v known=%v, want the same event's 0.25 known", third.CostUSD, third.CostKnown)
	}
	if len(h.calls(http.MethodGet, "/api/v1/events/e-1")) != 1 {
		t.Error("e-1 was read twice; one event is one read, however many runs it started")
	}

	// inv-5 has no event at all: nothing about it, and no cost to claim.
	last := runs[3]
	if last.ID != "inv-5" || last.Subject.Repo != "" || last.CostKnown {
		t.Errorf("run 3 = %+v, want a subject-less, cost-less queued run", last)
	}
	if last.End != nil {
		t.Errorf("run 3 end = %v, want nil while the run has not finished", last.End)
	}

	// The window is asked for as the hub takes it, and the whole page is asked for.
	calls := h.calls(http.MethodGet, "/api/v1/invocations")
	if got, want := calls[0].Query.Get("since"), "2026-10-21T00:00:00Z"; got != want {
		t.Errorf("since = %q, want %q", got, want)
	}
	if got := calls[0].Query.Get("pageSize"); got != "200" {
		t.Errorf("pageSize = %q, want 200", got)
	}
	if got, want := calls[0].Auth, "Bearer ainselp_user"; got != want {
		t.Errorf("Authorization = %q, want the caller's credential", got)
	}
	if got, want := h.calls(http.MethodGet, "/api/v1/observability/metrics/tokens/by-event")[0].Query.Get("range"), "7d"; got != want {
		t.Errorf("cost range = %q, want %q (the widest the hub accepts)", got, want)
	}
}

// TestRunsUnknownCostAndMissingSubject covers the two ways a run comes back incomplete:
// an event whose cost nobody measured, and — checked above — an event that is gone.
func TestRunsUnknownCostAndMissingSubject(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"e-3",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.get("/api/v1/events/e-3", `{"id":"e-3","timestamp":"2026-10-22T10:00:00Z","status":"matched",
		"payload":{"repository":{"full_name":"o/r"},"pull_request":{"number":4,"title":"Ship","head":{"ref":"feat"}}}}`)
	// The metrics endpoint is not ready — no log store yet. The work is still work.
	h.reply(http.MethodGet, "/api/v1/observability/metrics/tokens/by-event", http.StatusServiceUnavailable, `{}`)

	c := h.client()
	// Retries are not the subject of this test, so their waits do not need real time.
	c.transport.sleep = func(context.Context, time.Duration) error { return nil }
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Costs: true})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs))
	}

	run := runs[0]
	if run.Subject.Kind != forge.KindPull || run.Subject.Number != 4 || run.Subject.Branch != "feat" {
		t.Errorf("subject = %+v, want pull o/r#4 on branch feat", run.Subject)
	}
	if run.CostUSD != 0 || run.CostKnown {
		t.Errorf("cost = %v known=%v, want unknown rather than a zero that reads as free", run.CostUSD, run.CostKnown)
	}
}

// TestRunsNoConnectorIDsKeepsEveryRunOfTheNamedAgents checks the rule the work read
// path runs on: it names agents, not connectors. Naming no connector keeps every run
// of the named agents the listing answers with — no run is dropped for want of a
// connector the caller never named. Naming no agent remains the call that reads nothing.
func TestRunsNoConnectorIDsKeepsEveryRunOfTheNamedAgents(t *testing.T) {
	h := newHubServer(t)
	h.route(http.MethodGet, "/api/v1/invocations", func(w http.ResponseWriter, r *http.Request, _ int) {
		if agent := r.URL.Query().Get("agent"); agent != "" {
			t.Errorf("invocations were read with agent=%q, want no agent filter (one listing for every named agent)", agent)
		}
		writeInvocations(w,
			`{"id":"inv-1","agentName":"refiner","connector":"c-1","status":"success","startTime":"2026-10-22T10:00:00Z"}`,
			`{"id":"inv-2","agentName":"refiner","connector":"c-9","status":"success","startTime":"2026-10-22T10:05:00Z"}`)
	})
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Agents: []string{"refiner"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 2 {
		t.Errorf("runs = %+v, want every run of the named agent, whatever connector it came from", runs)
	}

	h.seen = nil
	runs, err = c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 0 || len(h.seen) != 0 {
		t.Errorf("a query naming no agent read the hub: runs %+v, calls %d", runs, len(h.seen))
	}
}

// TestRunsPagesThroughInvocations checks a week of work that does not fit on one page:
// the answer is every page of it, not the first.
func TestRunsPagesThroughInvocations(t *testing.T) {
	h := newHubServer(t)
	h.route(http.MethodGet, "/api/v1/invocations", func(w http.ResponseWriter, _ *http.Request, n int) {
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			_, _ = w.Write([]byte(`{"invocations":[{"id":"inv-1","agentName":"a-1","connector":"c-1","eventId":"e-1","status":"success","startTime":"2026-10-22T10:00:00Z"}],"total":2,"page":1,"pageSize":200,"totalPages":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"invocations":[{"id":"inv-2","agentName":"a-1","connector":"c-1","eventId":"e-1","status":"success","startTime":"2026-10-22T11:00:00Z"}],"total":2,"page":2,"pageSize":200,"totalPages":2}`))
	})
	h.get("/api/v1/events/e-1", `{"id":"e-1","payload":{"repository":{"full_name":"o/r"},"issue":{"number":1,"title":"T"}}}`)
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"a-1"}, Since: time.Unix(0, 0), Costs: true})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 2 || runs[0].ID != "inv-1" || runs[1].ID != "inv-2" {
		t.Fatalf("runs = %+v, want both pages' invocations", runs)
	}

	calls := h.calls(http.MethodGet, "/api/v1/invocations")
	if len(calls) != 2 {
		t.Fatalf("asked for %d pages, want 2", len(calls))
	}
	if got := calls[1].Query.Get("page"); got != "2" {
		t.Errorf("second page param = %q, want 2", got)
	}
}

// writeInvocations answers an invocation page with the items given, as one full page.
func writeInvocations(w http.ResponseWriter, items ...string) {
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `{"invocations":[%s],"total":%d,"page":1,"pageSize":200,"totalPages":1}`,
		strings.Join(items, ","), len(items))
}

// TestRunsReadsOneListingForTheNamedAgents checks the read scope the work pages ask for:
// ONE invocation listing, paginated to the end, read once for every named agent together —
// not one filtered read per agent, which on an observation page naming ~135 agents would be
// ~135 hub calls per page. The runs of an agent nobody named are dropped, and an invocation
// the hub hands back twice is still one run.
func TestRunsReadsOneListingForTheNamedAgents(t *testing.T) {
	h := newHubServer(t)
	h.route(http.MethodGet, "/api/v1/invocations", func(w http.ResponseWriter, r *http.Request, n int) {
		if agent := r.URL.Query().Get("agent"); agent != "" {
			t.Errorf("invocations were read with agent=%q, want no per-agent filter (one listing for every named agent)", agent)
		}
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			_, _ = w.Write([]byte(`{"invocations":[
				{"id":"inv-1","agentName":"a-1","connector":"c-1","status":"success","startTime":"2026-10-22T10:00:00Z"},
				{"id":"inv-2","agentName":"a-2","connector":"c-1","status":"success","startTime":"2026-10-22T10:05:00Z"},
				{"id":"inv-shared","agentName":"a-3","connector":"c-1","status":"success","startTime":"2026-10-22T10:10:00Z"},
				{"id":"inv-outsider","agentName":"a-4","connector":"c-1","status":"success","startTime":"2026-10-22T10:15:00Z"}
			],"total":5,"page":1,"pageSize":200,"totalPages":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"invocations":[
			{"id":"inv-3","agentName":"a-3","connector":"c-1","status":"success","startTime":"2026-10-22T11:00:00Z"},
			{"id":"inv-shared","agentName":"a-3","connector":"c-1","status":"success","startTime":"2026-10-22T10:10:00Z"},
			{"id":"inv-another","agentName":"a-5","connector":"c-1","status":"success","startTime":"2026-10-22T11:05:00Z"}
		],"total":5,"page":2,"pageSize":200,"totalPages":2}`))
	})
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"a-1", "a-2", "a-3"}, Since: time.Unix(0, 0), Costs: true,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}

	seen := map[string]int{}
	for _, run := range runs {
		seen[run.ID]++
	}
	if len(runs) != 4 || seen["inv-1"] != 1 || seen["inv-2"] != 1 || seen["inv-3"] != 1 || seen["inv-shared"] != 1 {
		t.Fatalf("runs = %+v, want exactly the named agents' runs (inv-1, inv-2, inv-3, inv-shared once each)", runs)
	}
	for _, dropped := range []string{"inv-outsider", "inv-another"} {
		if seen[dropped] != 0 {
			t.Errorf("run %s of an unnamed agent was kept", dropped)
		}
	}

	calls := h.calls(http.MethodGet, "/api/v1/invocations")
	if len(calls) != 2 {
		t.Fatalf("invocations were read %d times, want the one listing's 2 pages — not one read per agent", len(calls))
	}
	for i, call := range calls {
		if got := call.Query.Get("since"); got != time.Unix(0, 0).UTC().Format(time.RFC3339) {
			t.Errorf("read %d asked with since=%q, want the window asked for", i+1, got)
		}
	}
}

// TestRunsWithoutAgentsAsksNothing is the other half of the scope: an agent set that names
// nothing reads nothing. There is no agent whose work this plugin was set up to show, and
// reading every invocation on the hub to find that out is both slow and someone else's
// business.
func TestRunsWithoutAgentsAsksNothing(t *testing.T) {
	h := newHubServer(t)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Since: time.Unix(0, 0), Costs: true,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 0 {
		t.Errorf("runs = %+v, want none", runs)
	}
	if len(h.seen) != 0 {
		t.Errorf("hub was called %d times, want no call at all", len(h.seen))
	}
}

// TestRunsWithoutCostsSkipsTheCostEndpoint checks the now page's read: a run that has not
// finished has no cost to show, so the metrics endpoint is not asked for at all and every run
// comes back with its cost unknown rather than free.
func TestRunsWithoutCostsSkipsTheCostEndpoint(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"running","connector":"c-1","eventId":"e-1",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.get("/api/v1/events/e-1", `{"id":"e-1","payload":{"repository":{"full_name":"o/r"},"issue":{"number":1,"title":"T"}}}`)
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[
		{"event":"e-1","costUsd":1.25,"costReported":true}
	]}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0),
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs))
	}
	if n := len(h.calls(http.MethodGet, "/api/v1/observability/metrics/tokens/by-event")); n != 0 {
		t.Errorf("the cost endpoint was read %d times, want 0 (the query asked for no costs)", n)
	}
	if runs[0].CostKnown || runs[0].CostUSD != 0 {
		t.Errorf("run cost = %v known=%v, want unknown when no costs were asked for", runs[0].CostUSD, runs[0].CostKnown)
	}
	// The subject is still read: the now page links each run to the page it is about.
	if runs[0].Subject.Number != 1 || runs[0].Subject.Repo != "o/r" {
		t.Errorf("subject = %+v, want issue o/r#1 read without the costs", runs[0].Subject)
	}
}

// TestRunsReadsEventsConcurrently checks the fan-out the pages wait on: ten events read one
// after another at a tenth of a second each is a second of waiting for one page, read in
// parallel they arrive in a few hundred milliseconds.
func TestRunsReadsEventsConcurrently(t *testing.T) {
	const events = 10

	var items []string
	for i := 1; i <= events; i++ {
		items = append(items, fmt.Sprintf(
			`{"id":"inv-%d","agentName":"developer","status":"success","connector":"c-1","eventId":"e-%d","startTime":"2026-10-22T10:00:00Z"}`, i, i))
	}

	h := newHubServer(t)
	h.route(http.MethodGet, "/api/v1/invocations", func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeInvocations(w, items...)
	})
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)
	for i := 1; i <= events; i++ {
		path := fmt.Sprintf("/api/v1/events/e-%d", i)
		h.route(http.MethodGet, path, func(w http.ResponseWriter, _ *http.Request, _ int) {
			// One slow hub: each payload takes a tenth of a second to read.
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"e-1","payload":{"repository":{"full_name":"o/r"},"issue":{"number":1,"title":"T"}}}`))
		})
	}

	c := h.client()
	started := time.Now()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Costs: true,
	})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != events {
		t.Fatalf("got %d runs, want %d", len(runs), events)
	}
	for i, run := range runs {
		if run.Subject.Number != 1 {
			t.Fatalf("run %d subject = %+v, want the event's issue", i, run.Subject)
		}
	}
	// Ten events at 100 ms each is a second read one after another; bound generously so a
	// loaded machine is not the failure.
	if elapsed >= 500*time.Millisecond {
		t.Errorf("reading %d events took %s, want well under 500ms (they are read in parallel)", events, elapsed)
	}
}

// TestRunsTreatsAPendingTaskAsActive checks a run the hub is still retrying: the latest
// invocation has already failed, but the task behind it is pending and running, so the run
// is still work rather than a failure the Active page drops.
func TestRunsTreatsAPendingTaskAsActive(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-af0e5292","agentName":"developer","status":"failure","connector":"c-1",
		 "task":{"status":"pending","runState":"running"},"startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs))
	}
	if runs[0].Status != "running" {
		t.Errorf("run status = %q, want running while the hub still retries the task", runs[0].Status)
	}
}

// TestRunsTreatsAClaimedTaskAsActive checks a task a worker has claimed: the hub's task status
// is claimed rather than pending, and the run is still in progress.
func TestRunsTreatsAClaimedTaskAsActive(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-af0e5292","agentName":"developer","status":"failure","connector":"c-1",
		 "task":{"status":"claimed","runState":"running"},"startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)

	runs, err := h.client().Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "running" {
		t.Errorf("runs = %+v, want one running run while a worker holds the task", runs)
	}
}

// TestRunsTreatsAQueuedTaskAsQueued checks the same invocation read while the hub has the
// task queued: the run is queued, not the failure of the attempt before it.
func TestRunsTreatsAQueuedTaskAsQueued(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-af0e5292","agentName":"developer","status":"failure","connector":"c-1",
		 "task":{"status":"pending","runState":"queued"},"startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs))
	}
	if runs[0].Status != "queued" {
		t.Errorf("run status = %q, want queued while the task waits for an attempt", runs[0].Status)
	}
}

// TestRunsKeepsAFinishedTasksStatus checks the runs that are done keep the status the hub
// gives them: a completed task and an invocation with no task at all are both finished work.
func TestRunsKeepsAFinishedTasksStatus(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"failure","connector":"c-1",
		 "task":{"status":"completed","runState":"failure"},"startTime":"2026-10-22T10:00:00Z"},
		{"id":"inv-2","agentName":"reviewer","status":"success","connector":"c-1",
		 "startTime":"2026-10-22T10:10:00Z"}
	],"total":2,"page":1,"pageSize":200,"totalPages":1}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"developer", "reviewer"}, Since: time.Unix(0, 0)})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2", len(runs))
	}
	if runs[0].ID != "inv-1" || runs[0].Status != "failure" {
		t.Errorf("run 0 = %+v, want inv-1 keeping its failure", runs[0])
	}
	if runs[1].ID != "inv-2" || runs[1].Status != "success" {
		t.Errorf("run 1 = %+v, want inv-2 keeping its success", runs[1])
	}
}

func TestEventTypeFromPayload(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    string
	}{
		{
			name:    "pull request",
			payload: `{"repository":{"full_name":"o/r"},"pull_request":{"number":1}}`,
			want:    "pull_request",
		},
		{
			name:    "comment on an issue",
			payload: `{"repository":{"full_name":"o/r"},"issue":{"number":1},"comment":{"body":"hi"}}`,
			want:    "issue_comment",
		},
		{
			name:    "issue opened",
			payload: `{"repository":{"full_name":"o/r"},"issue":{"number":1}}`,
			want:    "issues",
		},
		{
			name:    "push",
			payload: `{"repository":{"full_name":"o/r"},"commits":[]}`,
			want:    "",
		},
		{
			// An event whose payload the hub stored empty, or that is not JSON at all:
			// no reading, and so no subject.
			name:    "not an object",
			payload: `[]`,
			want:    "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := eventTypeFromPayload([]byte(tt.payload)); got != tt.want {
				t.Errorf("eventTypeFromPayload = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRunsEventErrorStillFails checks the difference between an event the hub has thrown
// away and a hub that would not say: only the first is a run with an unknown subject, the
// second is a failed call — however many other events were read alongside it.
func TestRunsEventErrorStillFails(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[{"id":"inv-1","agentName":"a-1","connector":"c-1","eventId":"e-1","status":"success","startTime":"2026-10-22T10:00:00Z"}],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.reply(http.MethodGet, "/api/v1/events/e-1", http.StatusInternalServerError, `{}`)
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)

	c := h.client()
	_, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"a-1"}, Since: time.Unix(0, 0), Costs: true})
	if err == nil {
		t.Fatal("Runs succeeded with a hub that answered 500 for the event")
	}
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusInternalServerError {
		t.Errorf("error = %v, want it to carry the 500", err)
	}
}

// TestRunsEvent404IsAZeroSubject checks the one failure that is not a failure: an event past
// retention. The hub has the invocation and no longer has the payload, so nothing can say what
// the run was about — and the run stays in the list with a subject nobody can open rather than
// failing the whole read.
func TestRunsEvent404IsAZeroSubject(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"e-gone",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.reply(http.MethodGet, "/api/v1/events/e-gone", http.StatusNotFound, `{"error":"event not found"}`)
	h.get("/api/v1/observability/metrics/tokens/by-event", `{"range":"7d","rows":[]}`)

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Costs: true,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1 (a gone event is not a failed read)", len(runs))
	}
	if runs[0].Subject != (forge.Subject{}) {
		t.Errorf("subject = %+v, want the zero subject for an event the hub no longer has", runs[0].Subject)
	}
	if runs[0].CostKnown {
		t.Errorf("cost known = true, want false (no cost was measured for an event with no row)")
	}
}

// memCache is a SubjectCache kept in memory, for the checks a real store would make
// the hub test reach across packages for. It answers from what was put into it, so a
// second Runs over the same cache is the second read the tests assert on; getErr and
// putErr make either half fail, and puts counts the PutSubjects calls made.
type memCache struct {
	mu     sync.Mutex
	subs   map[string]forge.Subject
	getErr error
	putErr error
	puts   int
}

var _ SubjectCache = (*memCache)(nil)

func (c *memCache) Subjects(_ context.Context, eventIDs []string) (map[string]forge.Subject, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return nil, c.getErr
	}
	out := make(map[string]forge.Subject, len(eventIDs))
	for _, id := range eventIDs {
		if s, ok := c.subs[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (c *memCache) PutSubjects(_ context.Context, subjects map[string]forge.Subject, _ time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.putErr != nil {
		return c.putErr
	}
	c.puts++
	if c.subs == nil {
		c.subs = make(map[string]forge.Subject, len(subjects))
	}
	for id, s := range subjects {
		c.subs[id] = s
	}
	return nil
}

func (c *memCache) stored(id string) (forge.Subject, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.subs[id]
	return s, ok
}

func (c *memCache) putCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.puts
}

// subjectInvocations is the one page of invocations the cache tests answer with: two
// runs of this forge's connector, each behind its own event.
const subjectInvocations = `{"invocations":[
	{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"evt-1",
	 "startTime":"2026-10-22T10:00:00Z"},
	{"id":"inv-2","agentName":"refiner","status":"success","connector":"c-1","eventId":"evt-2",
	 "startTime":"2026-10-22T11:00:00Z"}
],"total":2,"page":1,"pageSize":200,"totalPages":1}`

// issueEvent is one event's answer, carrying an issue payload for the given number.
func issueEvent(id string, number int) string {
	return fmt.Sprintf(`{"id":%q,"timestamp":"2026-10-22T10:00:00Z","status":"matched",
		"payload":{"repository":{"full_name":"o/r"},"issue":{"number":%d,"title":"T%d"}}}`, id, number, number)
}

// TestRunsReadsCachedSubjectsWithoutFetching is the whole point of the cache: an event
// the plugin has already read is never read again. The test hub has no route for
// evt-1 at all, so a fetch would be an unexpected call — and the run still carries the
// subject the cache was seeded with.
func TestRunsReadsCachedSubjectsWithoutFetching(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"evt-1",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)

	cached := forge.Subject{Repo: "o/r", Number: 7, Kind: forge.KindIssue, Title: "Cached"}
	cache := &memCache{subs: map[string]forge.Subject{"evt-1": cached}}

	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Cache: cache,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs))
	}
	if runs[0].Subject != cached {
		t.Errorf("subject = %+v, want the cached %+v", runs[0].Subject, cached)
	}
	if n := len(h.calls(http.MethodGet, "/api/v1/events/evt-1")); n != 0 {
		t.Errorf("the hub was asked for evt-1 %d times, want 0 — its subject was already cached", n)
	}
}

// TestRunsFetchesAndCachesMisses is the other half: what the cache does not have is
// fetched — once — and handed to the cache, so the next read of the same page asks
// the hub for nothing.
func TestRunsFetchesAndCachesMisses(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", subjectInvocations)
	h.get("/api/v1/events/evt-1", issueEvent("evt-1", 1))
	h.get("/api/v1/events/evt-2", issueEvent("evt-2", 2))

	cache := &memCache{}
	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer", "refiner"}, Since: time.Unix(0, 0), Cache: cache,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2", len(runs))
	}
	for _, id := range []string{"evt-1", "evt-2"} {
		if n := len(h.calls(http.MethodGet, "/api/v1/events/"+id)); n != 1 {
			t.Errorf("%s was fetched %d times, want 1", id, n)
		}
	}
	if n := cache.putCount(); n != 1 {
		t.Errorf("PutSubjects was called %d times, want 1 (one page is one write)", n)
	}
	for _, id := range []string{"evt-1", "evt-2"} {
		if _, ok := cache.stored(id); !ok {
			t.Errorf("%s was not put into the cache", id)
		}
	}

	// The second page is the one the cache answers: no event is fetched again.
	if _, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer", "refiner"}, Since: time.Unix(0, 0), Cache: cache,
	}); err != nil {
		t.Fatalf("Runs(second): %v", err)
	}
	for _, id := range []string{"evt-1", "evt-2"} {
		if n := len(h.calls(http.MethodGet, "/api/v1/events/"+id)); n != 1 {
			t.Errorf("%s was fetched %d times across two pages, want 1", id, n)
		}
	}
}

// TestRunsCaches404AsNoSubject is the answer that is final too: an event the hub has
// already thrown away is put into the cache as the zero subject, so a page keeps on
// showing the run without asking a hub that has stopped answering for it.
func TestRunsCaches404AsNoSubject(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"evt-gone",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.reply(http.MethodGet, "/api/v1/events/evt-gone", http.StatusNotFound, `{"error":"event not found"}`)

	cache := &memCache{}
	c := h.client()
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Cache: cache,
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(runs) != 1 || runs[0].Subject != (forge.Subject{}) {
		t.Fatalf("runs = %+v, want one run with the zero subject", runs)
	}
	if got, ok := cache.stored("evt-gone"); !ok || got != (forge.Subject{}) {
		t.Errorf("cache holds %v for evt-gone (present: %v), want a stored zero subject", got, ok)
	}

	if _, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Cache: cache,
	}); err != nil {
		t.Fatalf("Runs(second): %v", err)
	}
	if n := len(h.calls(http.MethodGet, "/api/v1/events/evt-gone")); n != 1 {
		t.Errorf("the gone event was fetched %d times, want 1 — its 404 is a final answer", n)
	}
}

// TestRunsCacheErrorsDoNotFailRuns is the cache's place: it is a speed, not a
// dependency. A cache that cannot be read means everything is fetched; a cache that
// cannot be written means the runs are returned anyway. Neither fails the read.
func TestRunsCacheErrorsDoNotFailRuns(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", `{"invocations":[
		{"id":"inv-1","agentName":"developer","status":"success","connector":"c-1","eventId":"evt-1",
		 "startTime":"2026-10-22T10:00:00Z"}
	],"total":1,"page":1,"pageSize":200,"totalPages":1}`)
	h.get("/api/v1/events/evt-1", issueEvent("evt-1", 1))

	c := h.client()

	readFailed := &memCache{getErr: errors.New("cache down")}
	runs, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Cache: readFailed,
	})
	if err != nil {
		t.Fatalf("Runs with a cache that cannot be read: %v", err)
	}
	if len(runs) != 1 || runs[0].Subject.Number != 1 {
		t.Fatalf("runs = %+v, want the run fetched from the hub", runs)
	}

	writeFailed := &memCache{putErr: errors.New("cache full")}
	runs, err = c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0), Cache: writeFailed,
	})
	if err != nil {
		t.Fatalf("Runs with a cache that cannot be written: %v", err)
	}
	if len(runs) != 1 || runs[0].Subject.Number != 1 {
		t.Fatalf("runs = %+v, want the run fetched from the hub", runs)
	}
}

// TestRunsFetchErrorStillCachesWhatItRead checks that a failed event read does not
// discard the other final answers. The successful subject is cached even though Runs
// still fails because the second event has no answer.
func TestRunsFetchErrorStillCachesWhatItRead(t *testing.T) {
	h := newHubServer(t)
	h.get("/api/v1/invocations", subjectInvocations)
	h.get("/api/v1/events/evt-1", issueEvent("evt-1", 1))
	h.reply(http.MethodGet, "/api/v1/events/evt-2", http.StatusInternalServerError, `{}`)

	cache := &memCache{}
	c := h.client()
	if _, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer", "refiner"}, Since: time.Unix(0, 0), Cache: cache,
	}); err == nil {
		t.Fatal("Runs succeeded with a hub that answered 500 for one event")
	}
	if got, ok := cache.stored("evt-1"); !ok || got.Number != 1 {
		t.Errorf("cache holds %+v for evt-1 (present: %v), want the successful subject", got, ok)
	}
	if _, ok := cache.stored("evt-2"); ok {
		t.Error("the failed event was put into the cache")
	}
}

// TestRunsErrorsCarryNoCredential is the rule the whole package writes under: a
// credential never reaches a string a handler may print. Nothing Runs and company return
// names one, so the checks above assert on the errors they build.
func TestRunsErrorsCarryNoCredential(t *testing.T) {
	h := newHubServer(t)
	h.post(credentialsPath, http.StatusForbidden, `{"error":"forbidden"}`)

	c := h.client()
	_, err := c.Runs(WithBackground(context.Background()), RunsQuery{Connectors: []string{"c-1"}, Agents: []string{"a-1"}, Since: time.Unix(0, 0), Costs: true})
	if err == nil {
		t.Fatal("Runs succeeded with a hub that refused to mint a credential")
	}
	for _, leak := range []string{"ainselp", "Bearer"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error %q leaks a credential", err)
		}
	}
}

// TestCallWithoutCredentialOrBackgroundFails checks the guard behind ruling R21: a hub
// call made on a context that carries neither a caller's credential nor the background
// marker is a bug in the calling code, and it fails there — it does not silently reach
// the hub as the plugin. The marker is what makes background intent a decision at the
// entry point rather than an accident of a handler that forgot to stage a credential.
func TestCallWithoutCredentialOrBackgroundFails(t *testing.T) {
	h := newHubServer(t)

	c := h.client()
	_, err := c.ListAgents(context.Background())
	if err == nil {
		t.Fatal("ListAgents succeeded on a context with no credential and no background marker")
	}
	if want := "hub: no credential for this call"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	// The failure is local: nothing was asked of the hub — not the list, not even a
	// background mint the caller never authorised.
	if len(h.seen) != 0 {
		t.Errorf("hub was called %d times, want no call at all", len(h.seen))
	}
}

// TestRunsUnreachableHubStopsWaitingReads keeps a hub that does not answer from holding
// every queued event read for its full timeout: the first transport failure cancels the
// reads that have not started.
func TestRunsUnreachableHubStopsWaitingReads(t *testing.T) {
	h := newHubServer(t)
	var b strings.Builder
	b.WriteString(`{"invocations":[`)
	for i := 0; i < 40; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"inv-%d","agentName":"developer","status":"success","connector":"c-1","eventId":"evt-%d","startTime":"2026-10-22T10:00:00Z"}`, i, i)
	}
	b.WriteString(`],"total":40,"page":1,"pageSize":200,"totalPages":1}`)
	h.get("/api/v1/invocations", b.String())

	var events atomic.Int32
	for i := 0; i < 40; i++ {
		h.route(http.MethodGet, fmt.Sprintf("/api/v1/events/evt-%d", i), func(w http.ResponseWriter, _ *http.Request, _ int) {
			events.Add(1)
			// Dropping the connection is a transport error, not a status.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
		})
	}

	c := h.client()
	if _, err := c.Runs(WithBackground(context.Background()), RunsQuery{
		Connectors: []string{"c-1"}, Agents: []string{"developer"}, Since: time.Unix(0, 0),
	}); err == nil {
		t.Fatal("Runs succeeded with a hub that dropped every event read")
	}
	if n := events.Load(); n >= 40 {
		t.Errorf("the hub was asked for %d events, want the waiting reads stopped after the first failure", n)
	}
}
