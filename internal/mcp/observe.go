package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

// The five tools in this file are the MCP face of the routes that are not in
// server.go: the now page's runs, an agent's threads, one invocation's thread, and
// the observed-groups read and write. Each calls the same service method its route
// calls and refuses the same way, which is the rule every API route has an MCP
// tool (AInsel design decision, dpinsel 2026-12-16).

// -- the work reads the routes already had ------------------------------------------

// listNowTool is the tool for GET /api/now: the runs that are still going.
func listNowTool() mcp.Tool {
	return mcp.NewTool("list_now",
		mcp.WithDescription("List the AInsel runs that are still going — queued and running — with the issue or pull request each is working on and its page on the forge."),
		mcp.WithString("since", mcp.Description(`How far back to read: a whole number of days ("7d") or a moment in RFC 3339. Defaults to the last 30 days.`)),
		readOnlyHints(),
	)
}

func listNowHandler(w *api.WorkService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}
		since, err := parseSince(req.GetString("since", ""))
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		runs, err := w.NowSince(ctx, since)
		if err != nil {
			return mcp.NewToolResultError(toolError(err)), nil
		}
		out := make([]toolNowRun, 0, len(runs))
		for _, r := range runs {
			out = append(out, toolNowRun{
				ID:       r.ID,
				Agent:    r.Agent,
				Role:     r.Role,
				Status:   r.Status,
				Start:    formatTime(r.Start),
				End:      formatTimePtr(r.End),
				CostUSD:  cost(r.CostUSD, r.CostKnown),
				URL:      r.URL,
				IssueURL: r.IssueURL,
			})
		}
		return jsonResult(map[string]any{"runs": out, "reason": w.Reason(ctx)})
	}
}

// toolNowRun is one unfinished run as list_now answers it: who is running it, in
// what role, on which page, and the issue its pull is closing when it says.
type toolNowRun struct {
	ID       string   `json:"id"`
	Agent    string   `json:"agent"`
	Role     string   `json:"role"`
	Status   string   `json:"status"`
	Start    string   `json:"start"`
	End      *string  `json:"end"`
	CostUSD  *float64 `json:"costUsd"`
	URL      string   `json:"url"`
	IssueURL string   `json:"issueUrl,omitempty"`
}

// getAgentWorkTool is the tool for GET /api/agents/{name}/work.
func getAgentWorkTool() mcp.Tool {
	return mcp.NewTool("get_agent_work",
		mcp.WithDescription("List the threads one AInsel agent has touched, newest first — the issues and pull requests it ran on, each with its runs, cost and page on the forge."),
		mcp.WithString("name", mcp.Required(), mcp.Description("The agent's name, as the work lists it.")),
		mcp.WithString("since", mcp.Description(`How far back to read: a whole number of days ("7d") or a moment in RFC 3339. Defaults to the last 30 days.`)),
		readOnlyHints(),
	)
}

func getAgentWorkHandler(w *api.WorkService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}
		name := strings.TrimSpace(req.GetString("name", ""))
		if name == "" {
			return mcp.NewToolResultError(`required argument "name" is missing`), nil
		}
		since, err := parseSince(req.GetString("since", ""))
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		items, err := agentWork(ctx, w, name, since)
		if err != nil {
			return mcp.NewToolResultError(toolError(err)), nil
		}
		out := make([]toolItem, 0, len(items))
		for _, it := range items {
			out = append(out, compactItem(it))
		}
		return jsonResult(map[string]any{"items": out})
	}
}

// agentWork is the read the /api/agents/{name}/work route makes: the agent's runs
// over the window, grouped into threads, flattened the way the route flattens them.
func agentWork(ctx context.Context, w *api.WorkService, agent string, since time.Time) ([]work.Item, error) {
	groups, err := w.Work(ctx, api.Filter{Agent: agent, Since: since})
	if err != nil {
		return nil, err
	}
	items := make([]work.Item, 0, len(groups))
	for _, g := range groups {
		items = append(items, g.Items...)
	}
	return items, nil
}

// getInvocationWorkTool is the tool for GET /api/invocations/{id}/work.
func getInvocationWorkTool() mcp.Tool {
	return mcp.NewTool("get_invocation_work",
		mcp.WithDescription("Read what one invocation's run was about: the issue or pull request it worked on, with its runs, and what the item's other runs have cost."),
		mcp.WithString("id", mcp.Required(), mcp.Description("The invocation id.")),
		readOnlyHints(),
	)
}

func getInvocationWorkHandler(w *api.WorkService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}
		id := strings.TrimSpace(req.GetString("id", ""))
		if id == "" {
			return mcp.NewToolResultError(`required argument "id" is missing`), nil
		}
		got, err := w.InvocationWork(ctx, id)
		if err != nil {
			return mcp.NewToolResultError(toolError(err)), nil
		}
		if got == nil {
			return mcp.NewToolResultError("not found"), nil
		}
		return jsonResult(map[string]any{
			"item":              detailOf(got.Item),
			"siblingsCostUsd":   cost(got.SiblingsCostUSD, got.SiblingsCostKnown),
			"siblingsCostKnown": got.SiblingsCostKnown,
		})
	}
}

// -- the observed groups ---------------------------------------------------------------

// observeGetTool is the tool for GET /api/observe: which AInsel groups the plugin
// observes. Any caller may read it — the list is not secret.
func observeGetTool() mcp.Tool {
	return mcp.NewTool("observe_get",
		mcp.WithDescription("Read the AInsel group names the plugin observes: its work view shows the runs of the agents in these groups and no others. An empty list means the plugin observes nothing yet."),
		readOnlyHints(),
	)
}

func observeGetHandler(svc *api.ObserveService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}
		state, err := svc.Get(ctx)
		if err != nil {
			return mcp.NewToolResultError(toolErrorText(err)), nil
		}
		return jsonResult(state)
	}
}

// observeUpdateTool is the tool for PUT /api/observe: the observed-groups list,
// replaced whole. Admin-only, and the list is stored as given — every group
// with no agent visible to the caller comes back as a warning, not a refusal.
func observeUpdateTool() mcp.Tool {
	return mcp.NewTool("observe_update",
		mcp.WithDescription("Replace the list of AInsel group names the plugin observes. Admin-only: a non-admin call is refused and nothing is stored. Every name is stored as given; the answer carries a warning for each group in which the caller's agent list shows no agent (a typo, or not created yet?). The list replaces the old one whole."),
		mcp.WithArray("groups", mcp.Required(),
			mcp.Description("The whole observed-groups list: the AInsel group names to observe. An empty list observes nothing."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		writeHints(),
	)
}

func observeUpdateHandler(svc *api.ObserveService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := requireCredential(ctx); refused != nil {
			return refused, nil
		}
		caller, ok := hub.CallerFromContext(ctx)
		if !ok || caller.Kind != "user" || !caller.IsAdmin {
			return mcp.NewToolResultError("admin only"), nil
		}
		names, err := stringListArg(req, "groups")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		state, err := svc.Update(ctx, &caller, names)
		if err != nil {
			return mcp.NewToolResultError(toolErrorText(err)), nil
		}
		return jsonResult(state)
	}
}

// stringListArg reads a required string-array argument: a list of strings, and a
// list of nothing else.
func stringListArg(req mcp.CallToolRequest, name string) ([]string, error) {
	raw, present := req.GetArguments()[name]
	if !present || raw == nil {
		return nil, fmt.Errorf("required argument %q is missing", name)
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("argument %q must be a list of group names", name)
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a list of group names", name)
		}
		out = append(out, s)
	}
	return out, nil
}

// writeHints states the annotations of a state write: not read-only, and not
// destructive — it replaces a list whole, and deletes nothing of its own. A
// client reads absent hints as the worst case, so they are stated.
func writeHints() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
		mcp.WithOpenWorldHintAnnotation(false)(t)
	}
}

// toolErrorText is the refusal a route would answer with, as tool text: the
// routes and the tools render a failure from one function, so "the same refusal
// as the HTTP route" is a fact rather than a hope.
func toolErrorText(err error) string {
	_, message := api.RenderFailure(err)
	return message
}
