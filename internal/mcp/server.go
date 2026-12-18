// Package mcp is the plugin's MCP endpoint: the tools the plugin offers to the
// agents that call it, over the MCP streamable-HTTP transport. internal/server
// mounts it at /mcp without a method pattern, so the transport's GET, POST and
// DELETE requests on that one path all reach it.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

// pluginName is the MCP server identity: the plugin id, spelled here rather than
// read from the manifest (only the version comes from there). It has to equal the
// manifest's id, which is also the prefix AInsel puts on tool names — rename the
// plugin, rename this.
const pluginName = "forgejo"

// NewHandler builds the plugin's MCP endpoint: the read-only work tools and the
// observed-groups read and write — the seven tools of the seven API routes —
// over the streamable-HTTP transport, mounted as a plain http.Handler.
// StateLess mode keeps no session between requests, which is what the hub needs —
// it registers this server itself and re-syncs it by hitting /mcp directly every
// 30 s, from whichever replica the load balancer happens to reach.
//
// Every tool is registered for every caller, whatever kind they are: the hub
// lists a plugin's tools with its own background request and filters by audience
// itself, so a tool set that appeared only for some callers would look to the hub
// like a plugin with no tools at all.
//
// version is the plugin's version, taken from the parsed manifest, so the
// endpoint reports the same version the manifest and the API do. w is the same
// read path the API routes serve — the tools ask it the same questions and answer
// with what the caller on the context may see. observe is the same observed-groups
// service the API's routes serve from.
func NewHandler(version string, w *api.WorkService, observe *api.ObserveService) http.Handler {
	return mcpserver.NewStreamableHTTPServer(buildServer(version, w, observe),
		mcpserver.WithStateLess(true),
		// The hub leaves its headers on the request it proxies, and the transport
		// builds a tool call's context from that request — so the caller's
		// credential and the invocation the call belongs to ride along to the
		// tool, where only a context is handed over.
		mcpserver.WithHTTPContextFunc(requestContext),
	)
}

// buildServer assembles the tool registry every route of the API is mirrored by:
// one tool per API route, each calling the same service method its route calls.
func buildServer(version string, w *api.WorkService, observe *api.ObserveService) *mcpserver.MCPServer {
	s := mcpserver.NewMCPServer(pluginName, version, mcpserver.WithToolCapabilities(false))

	s.AddTool(listWorkTool(), listWorkHandler(w))
	s.AddTool(getWorkItemTool(), getWorkItemHandler(w))
	s.AddTool(listNowTool(), listNowHandler(w))
	s.AddTool(getAgentWorkTool(), getAgentWorkHandler(w))
	s.AddTool(getInvocationWorkTool(), getInvocationWorkHandler(w))
	s.AddTool(observeGetTool(), observeGetHandler(observe))
	s.AddTool(observeUpdateTool(), observeUpdateHandler(observe))

	return s
}

// requestContext carries the hub's headers onto a tool call's context: the
// credential the hub minted for the caller behind the request, and the invocation
// the call belongs to. Reading the headers is all this does: a value that cannot be
// used leaves the context as it came, because a caller must not lose a tool call
// over a header the hub wrote. The credential is staged for the hub call the tool
// makes back; a tool call that arrives without one is refused by the tools
// themselves rather than answered from the plugin's own identity.
func requestContext(ctx context.Context, r *http.Request) context.Context {
	if caller, ok := hub.CallerFromRequest(r); ok {
		ctx = hub.WithCaller(ctx, caller)
	}
	if cred := hub.CredentialFromRequest(r); cred != "" {
		ctx = hub.WithCredential(ctx, cred)
	}
	// InvocationIDFromRequest has already matched the header against the shape the
	// hub sends, so a value that is really a blob never rides along to a log line
	// or a filename downstream.
	if id := hub.InvocationIDFromRequest(r); id != "" {
		ctx = hub.WithInvocationID(ctx, id)
	}
	return ctx
}

// -- the tools ---------------------------------------------------------------------

// listWorkTool is the tool an agent asks when it wants to know what AInsel has been
// working on. The description names no qualified tool name: an operator reaches this
// tool through AInsel as forgejo_list_work and an agent through the hub as plain
// list_work, and one description has to serve both.
func listWorkTool() mcp.Tool {
	return mcp.NewTool("list_work",
		mcp.WithDescription("List the work AInsel agents did on Forgejo: the issues and pull requests they ran on, each with its runs, cost, and page on the forge, newest activity first."),
		mcp.WithString("repo", mcp.Description(`Narrow to one repository, by full name ("owner/repo"). Omit it for every repository this plugin was installed on.`)),
		mcp.WithString("agent", mcp.Description("Narrow to one agent, by name. What is left is still whole threads, with the other agents' runs cut out of them.")),
		mcp.WithString("since", mcp.Description(`How far back to read: a whole number of days ("7d") or a moment in RFC 3339. Defaults to the last 30 days.`)),
		readOnlyHints(),
	)
}

// getWorkItemTool is the tool that reads one thread: what ran on it and what it cost.
func getWorkItemTool() mcp.Tool {
	return mcp.NewTool("get_work_item",
		mcp.WithDescription("Read one Forgejo issue or pull request: the runs that worked on it, what they cost, and its page on the forge."),
		mcp.WithString("repo", mcp.Required(), mcp.Description(`The repository's full name ("owner/repo").`)),
		// An integer rather than a string: a number typed as text is the common
		// mistake, and a schema that says integer lets a client catch it before
		// the call.
		mcp.WithInteger("number", mcp.Required(), mcp.Description("The issue or pull request number within the repository.")),
		readOnlyHints(),
	)
}

// readOnlyHints states the tool annotations rather than leaving them to the
// defaults, which a client reads as the worst case: an absent hint is destructive.
// Both tools read the hub's record of work and write nothing, and the same
// arguments give the same answer.
func readOnlyHints() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(true)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
		mcp.WithOpenWorldHintAnnotation(false)(t)
	}
}

// listWorkHandler answers a tools/call for list_work.
func listWorkHandler(w *api.WorkService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}

		// The filters narrow the runs before work.Build groups them (the service's
		// doing), so what comes back is still threads rather than a run log with
		// holes in it.
		repo := strings.TrimSpace(req.GetString("repo", ""))
		agent := strings.TrimSpace(req.GetString("agent", ""))
		since, err := parseSince(req.GetString("since", ""))
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		groups, err := w.Work(ctx, api.Filter{Repo: repo, Agent: agent, Since: since})
		if err != nil {
			return mcp.NewToolResultError(toolError(err)), nil
		}

		// One flat list across the repositories, each item carrying its own
		// repository: the answer is read per thread, and a caller that asked for
		// everything gets the threads, not the grouping.
		items := make([]toolItem, 0, len(groups))
		for _, g := range groups {
			for _, it := range g.Items {
				items = append(items, compactItem(it))
			}
		}
		return jsonResult(map[string]any{"items": items})
	}
}

// getWorkItemHandler answers a tools/call for get_work_item: the one thread named by
// repository and number, with the runs that made it.
func getWorkItemHandler(w *api.WorkService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}

		// Both arguments are required, and each refusal names the one it is
		// missing: a caller that gave neither learns what to add.
		repo := strings.TrimSpace(req.GetString("repo", ""))
		if repo == "" {
			return mcp.NewToolResultError(`required argument "repo" is missing`), nil
		}
		number, err := req.RequireInt("number")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		item, err := w.Item(ctx, repo, number)
		if err != nil {
			return mcp.NewToolResultError(toolError(err)), nil
		}
		// Nothing was run under that number — or the plugin was never installed on
		// that repository. "no work here" is the honest answer, and an error is how
		// a caller learns to look somewhere else.
		if item == nil {
			return mcp.NewToolResultError("not found"), nil
		}
		return jsonResult(detailOf(*item))
	}
}

// -- the answers, in the shape the caller reads them ---------------------------------

// toolItem is one issue or pull request as list_work lists it: enough to point at
// the work and price it, with the pull requests of a thread nested under the issue
// they close.
type toolItem struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	URL    string `json:"url"`

	// CostUSD is null when any run of the item was never priced: an unknown cost
	// reads as unknown, not as a free week.
	CostUSD    *float64 `json:"costUsd"`
	DurationMs int64    `json:"durationMs"`
	Runs       int      `json:"runs"`

	LastActivity string     `json:"lastActivity"`
	PRs          []toolItem `json:"prs"`
}

// toolDetail is one thread as get_work_item reads it: the same identity as a
// toolItem, but with the runs themselves rather than a count of them.
type toolDetail struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	URL    string `json:"url"`

	CostUSD    *float64   `json:"costUsd"`
	DurationMs int64      `json:"durationMs"`
	Runs       []toolRun  `json:"runs"`
	PRs        []toolItem `json:"prs"`
}

// toolRun is one run of a thread: who ran it, in what role, how it ended, and what
// it cost — null when nobody measured.
type toolRun struct {
	ID     string  `json:"id"`
	Agent  string  `json:"agent"`
	Role   string  `json:"role"`
	Status string  `json:"status"`
	Start  string  `json:"start"`
	End    *string `json:"end"`

	CostUSD *float64 `json:"costUsd"`
}

// compactItem reduces a work item to the list shape, pulls and all: a thread's own
// runs counted, its finished time summed, its nested pull requests kept nested —
// the page a caller opens is per thread, and so is the work behind it.
func compactItem(it work.Item) toolItem {
	prs := make([]toolItem, 0, len(it.PRs))
	for _, pr := range it.PRs {
		prs = append(prs, compactItem(pr))
	}
	return toolItem{
		Repo:         it.Subject.Repo,
		Number:       it.Subject.Number,
		Kind:         string(it.Subject.Kind),
		Title:        it.Subject.Title,
		URL:          it.URL,
		CostUSD:      cost(it.CostUSD, it.CostKnown),
		DurationMs:   it.Duration.Milliseconds(),
		Runs:         len(it.Runs),
		LastActivity: formatTime(it.LastActivity),
		PRs:          prs,
	}
}

// detailOf expands a work item to the read-one shape: the runs spelled out one by
// one, the nested pull requests left compact.
func detailOf(it work.Item) toolDetail {
	runs := make([]toolRun, 0, len(it.Runs))
	for _, r := range it.Runs {
		runs = append(runs, toolRun{
			ID:      r.ID,
			Agent:   r.Agent,
			Role:    r.Role,
			Status:  r.Status,
			Start:   r.Start.Format(time.RFC3339),
			End:     formatTimePtr(r.End),
			CostUSD: cost(r.CostUSD, r.CostKnown),
		})
	}
	prs := make([]toolItem, 0, len(it.PRs))
	for _, pr := range it.PRs {
		prs = append(prs, compactItem(pr))
	}
	return toolDetail{
		Repo:       it.Subject.Repo,
		Number:     it.Subject.Number,
		Kind:       string(it.Subject.Kind),
		Title:      it.Subject.Title,
		URL:        it.URL,
		CostUSD:    cost(it.CostUSD, it.CostKnown),
		DurationMs: it.Duration.Milliseconds(),
		Runs:       runs,
		PRs:        prs,
	}
}

// cost hands back a measured cost as a pointer and an unmeasured one as nil, which
// marshals to a JSON null: the absence of a number is what says nobody priced this,
// where a 0 would say it was free.
func cost(usd float64, known bool) *float64 {
	if !known {
		return nil
	}
	return &usd
}

// formatTime writes a moment for a caller to read, and empty string for the zero
// time — a thread with no activity has no moment to name, and year 1 is not it.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// formatTimePtr is formatTime for a run that may not have finished, whose end is
// already a pointer: nil stays nil, and a finished run's end is written out.
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// -- what a tool says when it cannot answer -------------------------------------------

// requireCredential is ruling R21 at the tool's door: a call the hub forwarded with
// no credential is refused rather than answered from the plugin's own identity,
// which sees every group the chart grants it. nil means there is a credential and
// the tool may go on.
func requireCredential(ctx context.Context) *mcp.CallToolResult {
	if _, ok := hub.CredentialFromContext(ctx); ok {
		return nil
	}
	return mcp.NewToolResultError("missing credential")
}

// parseSince reads the list_work `since` argument the way the API reads its `since`
// parameter — the same grammar in both places, so one caller's week is never
// another caller's month: a whole number of days back ("7d"), a moment in
// RFC 3339, or nothing, which is the service's own default window.
//
// A value that is neither is refused with an error naming `since`, rather than
// read as the default: a caller that asks for six days and is handed a month has
// been told something it did not ask.
func parseSince(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if d, ok := daysBack(raw); ok {
		return time.Now().Add(-d), nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid since %q: give a window in days (\"7d\") or a moment in RFC 3339", raw)
	}
	return at, nil
}

// daysBack is the "<N>d" form: a whole number of days back from now. A negative
// count is not a window into the future, and a non-integer is not a window at all.
func daysBack(raw string) (time.Duration, bool) {
	digits, found := strings.CutSuffix(raw, "d")
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 {
		return 0, false
	}
	return time.Duration(n) * 24 * time.Hour, true
}

// toolError names what failed, in the one piece of wording a caller reads. It says
// which failure it is and nothing more — the hub's error text can name a resource
// the caller may not be able to see, and a tool result goes to whoever asked.
func toolError(err error) string {
	var se *hub.StatusError
	if errors.As(err, &se) && se.Code == http.StatusForbidden {
		// The caller's own credential was refused: this is theirs to act on.
		return "forbidden"
	}
	if errors.Is(err, api.ErrHubNotConfigured) {
		// Not the caller's fault and not the hub's: there is no hub to ask.
		return "hub not configured"
	}
	return "hub unavailable"
}

// jsonResult hands a tool's answer back as one text part holding JSON: the shape a
// calling agent parses, rather than prose it has to squint at.
func jsonResult(v any) (*mcp.CallToolResult, error) {
	body, err := json.Marshal(v)
	if err != nil {
		// Every value written here is marshable by construction; a failure is a
		// bug in this package, and says so as a tool error rather than a panic.
		return mcp.NewToolResultError("could not encode the answer"), nil
	}
	return mcp.NewToolResultText(string(body)), nil
}
