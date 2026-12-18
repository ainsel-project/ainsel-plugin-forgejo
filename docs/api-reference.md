# HTTP API

Everything the plugin's UI shows comes from these routes, and the UI reaches them the way
everything else does: through the hub's plugin proxy. `GET /api/work` on the plugin is
`GET /plugins/forgejo/api/work` on the hub, and that is the only way a browser ever calls
them — the NetworkPolicy admits only the hub and the event-gateway operator.

`internal/api/routes.go` `Routes()` is the single source of the API's surface: the mux is
built from exactly what it lists, and a parity test in `internal/mcp` fails when a route
has no MCP tool. **Every API route has an MCP tool** — anything the UI can call, an agent
or operator can call over MCP with the same parameters and the same answer.

## Two rules every route follows

**You are the caller.** The credential the hub forwards on the request goes on the
context, so every hub call the read makes is made *as the person who asked*, and the hub
answers with exactly what they may see. A request that arrives with no credential is
refused rather than answered from the plugin's own identity — a background read would see
every group the plugin is granted, and work nobody behind this request asked for has no
business arriving in a console.

**A bad parameter is refused, not defaulted.** `since` reads as a window in days (`7d`) or
a moment in RFC3339; anything else is a 400. A console that asks for a week and is handed a
month has been told something it did not ask.

Failures answer with the one field they have:

```json
{ "error": "invalid since" }
```

## Liveness and assets

Public, no caller credential:

| Route | |
|---|---|
| `GET /healthz` | Liveness and readiness. |
| `GET /ainsel-plugin.json` | The manifest the hub reads. |
| `GET /ui/…` | The built UI bundle, served under its manifest prefix. |
| `/mcp` | The MCP endpoint, any method. See [MCP Tools](mcp-tools). |

## The routes and their MCP tools

Seven routes, seven tools. Each tool calls the same service method its route calls.

| Route | Returns | Parameters | MCP tool |
|---|---|---|---|
| `GET /api/now` | The live board's runs: what is running and queued now. | `since` | `list_now` |
| `GET /api/work` | The work view: items grouped by repository, each with its runs, cost and Forgejo URL. | `since`, `repo`, `agent` | `list_work` |
| `GET /api/work/{owner}/{repo}/{number}` | One thread and every run that touched it. | — | `get_work_item` |
| `GET /api/agents/{name}/work` | The work one agent has touched. | `since` | `get_agent_work` |
| `GET /api/invocations/{id}/work` | The thread behind one run — what the invocation panel renders. | — | `get_invocation_work` |
| `GET /api/observe` | The observed AInsel group names: `{"groups":[…]}`. | — | `observe_get` |
| `PUT /api/observe` | Replace the observed-groups list. Body: `{"groups":[…]}`. **Admin only** — a non-admin caller gets `403 admin only` and nothing is stored. The answer carries `warnings` for names with no agent visible to the caller. | — | `observe_update` |

The work reads are `GET` and act as the caller. A number that is not a positive integer
is a 400; a thread no run has touched is a 404, not an empty answer.

Cost and duration are the hub's numbers, and the hub's cost series covers about seven days:
older runs read `null` and the UI shows "—".

## What is deliberately not here

- **No route that writes anything to AInsel or Forgejo.** The only write is
  `PUT /api/observe`, which changes the plugin's own list. The agents, their
  connector and the webhook are hand-made in AInsel and Forgejo; the plugin only
  reads them.
- **No route that reads another plugin's data.** The work view's runs are the hub's, and
  the hub decides what the caller may see.
- **No setup, settings or instances routes.** They belonged to the provisioning
  era and are gone; a request to `/api/setup/…` or `/api/settings` is a 404.

## Where to go next

- [Architecture](architecture) — how a read reaches the hub
- [MCP Tools](mcp-tools) — the same seven operations over MCP
