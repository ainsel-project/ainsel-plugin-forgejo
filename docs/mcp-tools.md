# MCP Tools

The plugin speaks MCP at `/mcp`, and the hub discovers those tools with its own
background request and filters them by **audience** before offering them to anyone.
Seven tools, one per API route — the rule is that **every API route has an MCP
tool**, so anything the UI can call, an agent or operator can call with the same
parameters and the same answer. Nothing here writes to Forgejo.

| Tool | Audience | Mirrors | |
|---|---|---|---|
| `list_now` | both | `GET /api/now` | The runs that are still going, with the page each works on. |
| `list_work` | both | `GET /api/work` | The threads AInsel agents worked on, with their runs, cost and forge page. |
| `get_work_item` | both | `GET /api/work/{owner}/{repo}/{number}` | One issue or pull request, and what ran on it. |
| `get_agent_work` | both | `GET /api/agents/{name}/work` | The threads one agent has touched. |
| `get_invocation_work` | both | `GET /api/invocations/{id}/work` | What one invocation's run was about, and what the item's other runs cost. |
| `observe_get` | both | `GET /api/observe` | The observed AInsel group names. |
| `observe_update` | operator | `PUT /api/observe` | Replace the observed-groups list. **Admin only.** |

An agent reaches these through the hub as plain `list_work` and `get_work_item`;
an operator's agent reaches the same tools prefixed — `forgejo_list_work`,
`forgejo_observe_update` — because two plugins can ship tools of the same shape.
One description has to serve both spellings.

All seven tools read the hub **as the caller**: a call that arrives with no
credential is refused with `missing credential` rather than answered from the
plugin's own identity.

## `list_now`

The AInsel runs that are still going — queued and running — each with the issue
or pull request it is working on, its page on the forge, and the issue a pull
request says it closes.

| Argument | |
|---|---|
| `since` | How far back: a whole number of days (`"7d"`) or a moment in RFC 3339. Defaults to the last 30 days. |

The answer carries a `reason` when the plugin observes no groups — the same
sentence the Live page shows.

## `list_work`

The work AInsel agents did on Forgejo: the issues and pull requests they ran on, each with
its runs, cost and page on the forge, newest activity first.

| Argument | |
|---|---|
| `repo` | Narrow to one repository by full name (`owner/repo`). Omit it for every repository in the observed groups. |
| `agent` | Narrow to one agent by name. What is left is still whole threads, with the other agents' runs cut out of them. |
| `since` | How far back: a whole number of days (`"7d"`) or a moment in RFC 3339. Defaults to the last 30 days. |

## `get_work_item`

One Forgejo issue or pull request: the runs that worked on it, what they cost, and its page
on the forge.

| Argument | |
|---|---|
| `repo` | **Required.** The repository's full name (`owner/repo`). |
| `number` | **Required.** The issue or pull request number — an integer, because a number typed as text is the common mistake and a schema that says integer lets a client catch it first. |

## `get_agent_work`

The threads one agent has touched, newest first.

| Argument | |
|---|---|
| `name` | **Required.** The agent's name, as the work lists it. |
| `since` | As in `list_work`. |

## `get_invocation_work`

What one invocation's run was about: the thread it worked on, its runs, and what
the item's other runs have cost.

| Argument | |
|---|---|
| `id` | **Required.** The invocation id. |

## `observe_get`

The observed-groups read: `{"groups":[…]}`, the AInsel group names whose
agents' work the plugin shows. It asks the hub for nothing, so it answers for
any caller — the list is read on every work request anyway.

## `observe_update`

| Argument | |
|---|---|
| `groups` | **Required.** The full list of group names to observe. Replaces the whole list; names are trimmed, empties dropped, repeats answered once, and the list stored sorted. |

The caller must be a signed-in **admin user** — a non-admin is refused with
`admin only` and nothing is stored. Unknown names are **not** refused: the hub
denies plugins the group-list route, so the tool stores every name as given and
answers with a `warnings` entry for each stored group whose agent list shows no
agent for the caller ("no agents visible in group … (typo, or not created yet?)").
The list is read on every request, so a saved change applies at once — no
restart. This is the same list and the same rules as the Settings page's save
(`PUT /api/observe`).

## What is not here

The agents' forge tools — `get_issue_by_index`, `create_pull_request`,
`submit_pull_review` and the rest — belong to the **Forgejo MCP server** each
hand-made agent is wired to in AInsel, which is the upstream
[`agentic-forges/forgejo-mcp`](https://git.b4mad.industries/agentic-forges/forgejo-mcp)
you deploy and point the agents at. The plugin never implements forge writes:
it only reads what the agents did.

## Where to go next

- [HTTP API](api-reference) — the same surface over HTTP, which is what the console uses
- [Architecture](architecture) — how a read reaches the hub
