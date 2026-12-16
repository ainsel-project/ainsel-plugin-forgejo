package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

var _ Client = (*HTTPClient)(nil)

// pluginID is this plugin's id: the one the manifest declares and the hub registered the
// Plugin CR under. It is spelled here rather than read from the manifest, because the
// call that needs it is the very first one a plugin makes and has to work before
// anything has parsed a manifest.
const pluginID = "forgejo"

// credentialsPath is where a plugin mints its own background credential: a POST with no
// body and no auth, which the hub answers only when the request comes from one of the
// plugin's verified pod IPs. It is not an /api/v1 route, so the route gate — and with it
// every permission — is out of the way; the address is the authentication.
const credentialsPath = "/api/internal/plugins/" + pluginID + "/credentials"

// listPageSize is AInsel's maximum page size. Reading a collection at its default of 50
// would be a round trip per fifty resources for a hub that lets the whole page be asked
// for at once.
const listPageSize = 200

// backgroundRenewBefore is how early a cached background credential is replaced. A call
// that starts a moment before the token expires would be refused for being a moment
// late, so the mint happens while there is still margin on the credential in hand.
const backgroundRenewBefore = 30 * time.Second

// maxConcurrentEventReads is how many event payloads Runs keeps in flight at once. One page
// is up to listPageSize invocations and the distinct events behind them are nearly that many:
// read one after another, each is a round trip to the hub, which is what made a page of the
// work list take seconds. Eight is a fan-out a hub on the same cluster answers without the
// reads queueing behind one another in its own connection pool.
const maxConcurrentEventReads = 8

// costRange is the window the token metrics are read over. AInsel accepts at most 7d on
// that endpoint (template issue #11), so a run whose event is older than a week has no
// cost to read and is reported as unknown — never as free.
const costRange = "7d"

// HTTPClient is the Client that calls a real hub over HTTP, on the transport the
// template's NewClient built. It is the caller's hands: every method sends the
// credential staged on the context (ruling R17), and the plugin's own background
// credential only on a context deliberately marked WithBackground — the work that has
// no user behind it: a webhook arriving, a poll, a sync. A call made on a context with
// neither is refused, so one that forgot its caller never acts as the plugin.
type HTTPClient struct {
	transport *Transport

	// now is the clock the credential cache reads. A field so a test can move time
	// instead of waiting for it.
	now func() time.Time

	// mu guards the cached background credential, which any goroutine in the plugin
	// may need at any time. It is held across the mint so two goroutines that start
	// out with no token do not both go minting one.
	mu          sync.Mutex
	bgToken     string
	bgExpiresAt time.Time
}

// NewHTTPClient builds the hub client for a hub reached over t. No transport means no
// hub — NewTransport hands one back only for a non-empty HUB_URL — and then no client
// comes back either, which is how every caller here learns to skip the call rather than
// fail it.
func NewHTTPClient(t *Transport) *HTTPClient {
	if t == nil {
		return nil
	}
	return &HTTPClient{transport: t, now: time.Now}
}

// get reads one path as the caller of ctx. It is the transport's verb with the
// credential resolved, which is the only thing a call made through this client
// adds to a call made through the transport.
func (c *HTTPClient) get(ctx context.Context, path string, query url.Values, out any) error {
	cred, err := c.credential(ctx)
	if err != nil {
		return err
	}
	return c.transport.GetJSON(ctx, cred, path, query, out)
}

// credential is the credential to call the hub with: the caller's own when their request
// is behind this call, so the hub answers with exactly what they may see; the plugin's
// own only on a context marked WithBackground, which is how an entry point says this
// work has no user behind it. A context with neither is a call that should not be made:
// it fails here, without asking the hub anything, rather than silently acting as the
// plugin (ruling R21).
func (c *HTTPClient) credential(ctx context.Context) (string, error) {
	if cred := credentialFromContext(ctx); cred != "" {
		return cred, nil
	}
	if backgroundFromContext(ctx) {
		return c.mintBackground(ctx)
	}
	return "", errors.New("hub: no credential for this call")
}

// CredentialError is the failure of the plugin's own background-credential mint: the
// hub refusing or not answering the credentials endpoint the plugin asks for its token
// at. It is typed because its status is not about a resource. A mint that answers 404
// (the endpoint not up yet, right after a rollout) unwraps to a *StatusError{404} that
// is otherwise indistinguishable from a delete answering that the resource is gone —
// and "the resource is gone" is a completed deletion while "the mint failed" is not.
// Anything that classifies a failure as "already gone" must therefore exclude a chain
// containing this error.
type CredentialError struct {
	Err error
}

func (e *CredentialError) Error() string { return "hub background credential: " + e.Err.Error() }

func (e *CredentialError) Unwrap() error { return e.Err }

// mintBackground returns the plugin's own credential, minted from a hub that authenticates
// the request by the pod's address: five minutes valid, cached, and re-minted before it
// expires rather than after. It acts only for the groups the chart lists under
// plugin.groupAccess, which is what the hub hands a plugin-kind caller.
//
// The token is never logged and never appears in an error: the text here names the
// failure, not the credential. Every failure is a *CredentialError, so a caller can tell
// "the hub would not give me a token" from "the hub refused the call I made with one".
func (c *HTTPClient) mintBackground(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.bgToken != "" && c.now().Before(c.bgExpiresAt.Add(-backgroundRenewBefore)) {
		return c.bgToken, nil
	}

	var res struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expiresAt"`
	}
	// No credential on the call that asks for one: this is the one request the plugin
	// makes as itself.
	if err := c.transport.PostJSON(ctx, "", credentialsPath, nil, &res); err != nil {
		return "", &CredentialError{Err: err}
	}
	if res.Token == "" {
		return "", &CredentialError{Err: errors.New("no token in the answer")}
	}
	expiresAt, err := time.Parse(time.RFC3339, res.ExpiresAt)
	if err != nil {
		return "", &CredentialError{Err: fmt.Errorf("expiry: %w", err)}
	}

	c.bgToken, c.bgExpiresAt = res.Token, expiresAt
	return c.bgToken, nil
}

// -- listing ------------------------------------------------------------------------

// listPage is the envelope every paginated hub list answers with. (Invocations name
// theirs differently — see invocationsSince.)
type listPage[T any] struct {
	Items      []T `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	TotalPages int `json:"totalPages"`
}

// listAll reads a hub collection to the end. One page of it is a part of the truth, and
// a wizard that lists only the first 200 triggers would tell an admin their install has
// fewer than it does, so the pages are followed until the answer says there are no more
// — an empty page stops too, in case a hub is ever behind on its own page count.
func listAll[T any](ctx context.Context, c *HTTPClient, path string, query url.Values) ([]T, error) {
	var out []T
	for page := 1; ; page++ {
		q := cloneQuery(query)
		q.Set("page", strconv.Itoa(page))
		q.Set("pageSize", strconv.Itoa(listPageSize))

		var resp listPage[T]
		if err := c.get(ctx, path, q, &resp); err != nil {
			return nil, err
		}
		out = append(out, resp.Items...)
		if len(resp.Items) == 0 || page >= resp.TotalPages {
			return out, nil
		}
	}
}

// cloneQuery copies a caller's filters so setting the page on them cannot write into a
// url.Values the caller still holds.
func cloneQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, vs := range q {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// ListAgents reads the collection whose items name themselves with an id and a
// display name, which is what a Ref is.
func (c *HTTPClient) ListAgents(ctx context.Context) ([]Ref, error) {
	// The work read path names the agents to read by their id, and shows each by
	// its display name.
	return listAll[Ref](ctx, c, "/api/v1/agents", nil)
}

// ListGroups reads the hub's group list, as the caller. Unlike the other collections
// here the group list is one JSON array rather than a paginated envelope — the hub
// answers it whole — so it is one read, decoded straight into Refs: the name is the
// half an observed-groups write is validated against.
func (c *HTTPClient) ListGroups(ctx context.Context) ([]Ref, error) {
	var refs []Ref
	if err := c.get(ctx, "/api/v1/groups", nil, &refs); err != nil {
		return nil, err
	}
	return refs, nil
}

type invocationItem struct {
	ID        string          `json:"id"`
	AgentName string          `json:"agentName"`
	Status    string          `json:"status"`
	Connector string          `json:"connector"`
	EventID   string          `json:"eventId"`
	StartTime time.Time       `json:"startTime"`
	EndTime   *time.Time      `json:"endTime"`
	Task      *invocationTask `json:"task"`
}

// invocationTask is the task an invocation was one attempt at: while the hub still retries
// it, the invocation carries the latest attempt and the task says the work is not over.
type invocationTask struct {
	Status   string `json:"status"`
	RunState string `json:"runState"`
}

// Runs reads the runs the hub recorded as the query asks and assembles them into the work
// list's shape: the invocation for the identity and the timing, the event behind it for the
// issue or pull request it was about, and — when the query asks for costs — the token metrics
// for what it cost.
//
// The scope is the caller's own rather than the hub's whole story: one invocation listing,
// paginated to the end, is read once and keeps only the named agents' invocations. The old
// shape — one filtered listing read per agent — cost one hub call per agent per page, which
// on an observation page naming ~135 agents was ~135 calls; the listing answers every agent's
// invocations in the window in a handful of pages either way. A connector list, when one is
// named, keeps only the runs whose event came from those connectors; naming none keeps every
// run of the named agents. A query naming no agent names nothing to read and asks the hub
// nothing.
//
// The events behind the runs are read in parallel, and the cost metrics alongside them: one
// page is 200 runs, and a page that waits for each read in turn is a page that takes as long
// as the hub has round trips.
func (c *HTTPClient) Runs(ctx context.Context, q RunsQuery) ([]work.Run, error) {
	want := make(map[string]bool, len(q.Connectors))
	for _, id := range q.Connectors {
		want[id] = true
	}
	agents := uniqueIDs(q.Agents)
	if len(agents) == 0 {
		return []work.Run{}, nil
	}
	wantedAgent := make(map[string]bool, len(agents))
	for _, id := range agents {
		wantedAgent[id] = true
	}

	invocations, err := c.invocationsSince(ctx, "", q.Since)
	if err != nil {
		return nil, err
	}

	// Keep the named agents' runs, and collect the distinct events behind them: one event
	// can start several runs — one trigger matching several agents, or the same event retried —
	// and its payload is the same read every time, so it is read once for all of them. An
	// invocation the hub hands back twice is answered once: the invocation id is the run's
	// identity, and a run counted twice would be work counted twice.
	kept := make([]invocationItem, 0, len(invocations))
	eventIDs := make([]string, 0, len(invocations))
	seenEvent := make(map[string]bool, len(invocations))
	seenRun := make(map[string]bool, len(invocations))
	for _, inv := range invocations {
		if !wantedAgent[inv.AgentName] || seenRun[inv.ID] {
			continue
		}
		if len(want) > 0 && !want[inv.Connector] {
			continue
		}
		seenRun[inv.ID] = true
		kept = append(kept, inv)
		if inv.EventID != "" && !seenEvent[inv.EventID] {
			seenEvent[inv.EventID] = true
			eventIDs = append(eventIDs, inv.EventID)
		}
	}

	// The subject cache is asked before the hub is: an event the plugin has already read
	// has its answer at home, and the ~20 KB payload behind it is not worth fetching a
	// second time. A cache that cannot be read is logged and skipped — the hub then
	// answers for every event, which is exactly the old behaviour, never a failed read.
	subjects := make(map[string]forge.Subject, len(eventIDs))
	toFetch := eventIDs
	if q.Cache != nil && len(eventIDs) > 0 {
		cached, err := q.Cache.Subjects(ctx, eventIDs)
		if err != nil {
			log.Printf("hub: subject cache read: %v", err)
		} else {
			for id, subject := range cached {
				subjects[id] = subject
			}
			toFetch = make([]string, 0, len(eventIDs))
			for _, id := range eventIDs {
				if _, ok := cached[id]; !ok {
					toFetch = append(toFetch, id)
				}
			}
		}
	}
	// newSubjects holds only what this call read from the hub — including the zero
	// subjects of 404s, whose answer is final too — and is what the cache is offered.
	newSubjects := make(map[string]forge.Subject, len(toFetch))

	// The event payloads and, when the caller's page shows costs, the token metrics are read
	// together rather than in turn. The metrics answer for the whole window in one call, so a
	// page that read them after its events paid for a round trip it could have had for free —
	// and a page that shows no cost never asks for them at all.
	readCtx, cancelReads := context.WithCancel(ctx)
	defer cancelReads()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		costs   map[string]tokenRow
		readErr error
	)

	if q.Costs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A hub that cannot answer for its metrics is costsByEvent's to swallow: a work
			// list without costs is a shorter truth than no work list at all.
			costs = c.costsByEvent(readCtx)
		}()
	}

	// A semaphore rather than a goroutine per event: a page of distinct events is up to a
	// page of runs, and a hub is not obliged to answer a hundred reads at once.
	sem := make(chan struct{}, maxConcurrentEventReads)
	for _, eventID := range toFetch {
		wg.Add(1)
		go func(eventID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-readCtx.Done():
				return
			}

			subject, err := c.subjectForEvent(readCtx, eventID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if readErr == nil {
					readErr = err
				}
				// One event the hub would not answer fails the read — there is no honest
				// page to show without it — so the reads still waiting stop instead of
				// asking a hub that is already in trouble for more.
				cancelReads()
				return
			}
			subjects[eventID] = subject
			newSubjects[eventID] = subject
		}(eventID)
	}
	wg.Wait()
	if readErr != nil {
		return nil, readErr
	}

	// The read answered, so what it saw of the hub is worth keeping: the next page
	// asks the cache before it asks the hub. A cache that cannot be written is
	// logged and let go — the runs are the answer either way.
	if q.Cache != nil && len(newSubjects) > 0 {
		if err := q.Cache.PutSubjects(ctx, newSubjects, time.Now()); err != nil {
			log.Printf("hub: subject cache write: %v", err)
		}
	}

	runs := make([]work.Run, 0, len(kept))
	for _, inv := range kept {
		run := work.Run{
			ID:        inv.ID,
			Agent:     inv.AgentName,
			Status:    inv.Status,
			Connector: inv.Connector,
			Start:     inv.StartTime,
			End:       inv.EndTime,
		}
		// A failed attempt is not a finished run while the hub still retries the task
		// behind it: the runState names what the task is doing, and anything else the hub
		// reports for a pending or claimed task — claimed is a worker on it right now — is
		// still work in progress.
		if inv.Task != nil && (inv.Task.Status == "pending" || inv.Task.Status == "claimed") {
			run.Status = work.StatusRunning
			if inv.Task.RunState == work.StatusQueued || inv.Task.RunState == work.StatusRunning {
				run.Status = inv.Task.RunState
			}
		}
		if inv.EventID != "" {
			// The read either answered or failed the call above; an event the hub no longer
			// holds is the zero subject its 404 left in this map.
			run.Subject = subjects[inv.EventID]
			if row, ok := costs[inv.EventID]; ok {
				run.CostUSD = row.CostUSD
				run.CostKnown = row.CostReported
			}
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// uniqueIDs is a list of ids with the repeats and the empty ones taken out, in the order the
// caller named them. A caller that named the same agent twice would otherwise read that
// agent's invocations twice and learn nothing new from the second read.
func uniqueIDs(in []string) []string {
	var out []string
	seen := make(map[string]bool, len(in))
	for _, id := range in {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// invocationsSince reads the invocation pages since a moment. An empty agent sends no
// `agent=` filter and reads every agent's invocations — which is what the work read path
// asks for now that one listing serves every observed agent at once.
//
// The envelope names its list "invocations" rather than "items" — the one collection that
// does — which is why this is its own loop rather than another use of listAll.
func (c *HTTPClient) invocationsSince(ctx context.Context, agent string, since time.Time) ([]invocationItem, error) {
	var out []invocationItem
	for page := 1; ; page++ {
		q := url.Values{
			"since":    {since.UTC().Format(time.RFC3339)},
			"page":     {strconv.Itoa(page)},
			"pageSize": {strconv.Itoa(listPageSize)},
		}
		if agent != "" {
			q.Set("agent", agent)
		}
		var resp struct {
			Invocations []invocationItem `json:"invocations"`
			TotalPages  int              `json:"totalPages"`
		}
		if err := c.get(ctx, "/api/v1/invocations", q, &resp); err != nil {
			return nil, err
		}
		out = append(out, resp.Invocations...)
		if len(resp.Invocations) == 0 || page >= resp.TotalPages {
			return out, nil
		}
	}
}

// subjectForEvent reads what one event was about. Runs reads the events behind its page in
// parallel and keeps each answer once, so this says nothing about caching: one read, one event.
//
// An event past retention answers 404: the hub no longer has the payload, so nothing here can
// say what the run was about. With no subject to link to, work.Build drops the run from the
// work view — a reader could not open anything a zero subject names.
//
// blocked: AInsel addition 2 (durable run subject) — once the hub keeps a run's subject past
// the event's retention, a run whose event is gone keeps its place in the work view instead of
// dropping out of it.
func (c *HTTPClient) subjectForEvent(ctx context.Context, eventID string) (forge.Subject, error) {
	var ev struct {
		Payload json.RawMessage `json:"payload"`
	}
	err := c.get(ctx, "/api/v1/events/"+url.PathEscape(eventID), nil, &ev)
	var se *StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return forge.Subject{}, nil
	}
	if err != nil {
		return forge.Subject{}, err
	}

	subject, _ := forge.SubjectFromEvent(eventTypeFromPayload(ev.Payload), ev.Payload)
	return subject, nil
}

// blocked: AInsel addition 2 (durable run subject) — the hub stores an event's type in
// its webhook headers and serves neither the header nor a subject, so until it serves
// one the type has to be inferred from the payload's shape (ruling R10).
//
// eventTypeFromPayload is that inference: which of Forgejo's keys the payload carries
// says which event it came from. It is a guess with a known blur — a comment on a pull
// request carries pull_request too, and reads here as a pull request rather than as the
// comment on it — which is exactly what a durable subject would settle.
func eventTypeFromPayload(payload []byte) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return ""
	}
	_, hasIssue := fields["issue"]
	_, hasComment := fields["comment"]
	_, hasPull := fields["pull_request"]

	switch {
	case hasPull:
		return "pull_request"
	case hasIssue && hasComment:
		return "issue_comment"
	case hasIssue:
		return "issues"
	default:
		// A push, a package event, anything else: forge.SubjectFromEvent has no
		// reading for it and says so.
		return ""
	}
}

// tokenRow is one event's measured tokens, as the metrics endpoint reports them.
type tokenRow struct {
	Event        string  `json:"event"`
	CostUSD      float64 `json:"costUsd"`
	CostReported bool    `json:"costReported"`
}

// costsByEvent reads the last seven days of token metrics and indexes them by event id.
//
// A hub that cannot answer this — no log store yet, an observability outage — is answered
// with no costs rather than with a failed run list: a run's cost is unknown for anything
// older than this window anyway, and a work list without costs is a shorter truth than
// no work list at all.
func (c *HTTPClient) costsByEvent(ctx context.Context) map[string]tokenRow {
	var resp struct {
		Rows []tokenRow `json:"rows"`
	}
	if err := c.get(ctx, "/api/v1/observability/metrics/tokens/by-event",
		url.Values{"range": {costRange}}, &resp); err != nil {
		return nil
	}
	rows := make(map[string]tokenRow, len(resp.Rows))
	for _, row := range resp.Rows {
		rows[row.Event] = row
	}
	return rows
}
