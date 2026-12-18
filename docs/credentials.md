# Credentials and Access

The observation-only plugin holds no credentials. It has no site-admin token,
no bot tokens, no LLM keys, no webhook secret and no background identity: it
creates nothing, writes nothing, and keeps nothing secret. This page is what
remains of the question — who acts, and what may the plugin call.

## You are the caller

Every route and every MCP tool call is made **as the signed-in caller**: the
credential the hub forwards goes on the request, every hub read behind it is
made with that credential, and the hub answers with exactly what the caller may
see. A call that arrives with no credential is refused (`missing credential`)
rather than answered from the plugin's own identity — the plugin has one, but
never uses it to read work nobody asked for.

## What the plugin may call

The manifest declares three permissions, all reads, each one a hub call the
plugin makes:

| Permission | Hub call behind it |
|---|---|
| `invocations:read` | `GET /api/v1/invocations` and `/api/v1/events/{id}` — the runs and their events. |
| `observability:read` | the token metrics — the cost figures. |
| `agents:read` | the agent list the observed groups filter. |

There is no `groups:read`: the hub's vocabulary has none, and it denies plugins
the group-list route anyway. That is why `observe_update` stores unknown group
names with a warning instead of validating them — see [MCP Tools](mcp-tools).

An admin approves them, or `plugin.approvedPermissions` pre-approves them at
install.

## Who may change what

- **The observed-groups list** — admins only. `PUT /api/observe` and
  `observe_update` refuse a non-admin with `admin only` and store nothing. The
  list is the plugin's own store, not an AInsel resource.
- **Everything else** — nothing. The plugin writes to no AInsel resource and to
  no Forgejo. The agents, their connector and the webhook are hand-made in
  AInsel and edited there, in the console, by whoever owns them.

## The store

The SQLite file under `/data` holds the observed group names and the
event-subject cache. No secret. The provisioning era's install rows and settings
(including the LLM keys an older version once forwarded) are gone with the code
that read them; the `installs` table is dropped at start.

## Where to go next

- [Architecture](architecture) — the read path and the store
- [Troubleshooting](troubleshooting) — a group that will not save, a route that answers 403
