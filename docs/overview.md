# Overview

The Forgejo plugin is the half of AInsel that knows what AInsel agents did on a
Forgejo forge. It shows repositories, issues, pull requests and the runs that
touched them, with time, cost and links back to Forgejo — for the agents you set
up by hand, in the AInsel groups you tell the plugin about.

It is an [AInsel plugin](https://github.com/ainsel-project/ainsel/blob/main/docs/writing-a-plugin.md):
one container, one manifest, its own UI bundle, its own MCP server, its own Helm
chart. It is **observation only**: it provisions nothing, writes nothing to
Forgejo, and keeps nothing of the agents' configuration. It adds three pages to
AInsel's console.

## What it gives you

| | |
|---|---|
| **A picture of the work** | Every issue, pull request and run an AInsel agent touched, grouped by repository, with duration, cost and a link to the thread on Forgejo. See [Work View](work-view). |
| **A live board** | The last 24 hours across the observed groups: what is running, what is queued, what just finished, and each agent's day. See [Live Board](live-board). |
| **One tool per route** | Seven read-or-observe MCP tools, one for each API route — an agent or operator can call over MCP anything the UI calls, with the same parameters and the same answer. See [MCP Tools](mcp-tools). |

## How the agents are set up now

The plugin does not create agents. You make them in AInsel:

- **One group per Forgejo organisation.** Each organisation's agents live in
  their own AInsel group.
- **A connector and the organisation's webhook.** The group has a connector
  receiving the Forgejo organisation webhook, so the agents are woken by issues,
  comments and pull requests.
- **One refiner, developer and reviewer per repository.** Three agents in the
  group, one per role per repository. An agent's display name ends with its
  role: `…-refiner`, `…-developer`, `…-reviewer`. The plugin reads the role off
  that suffix — an agent renamed without one keeps its runs with an empty role.

Then tell the plugin which groups to observe: add the group on the plugin's
**Settings** page (admin only), or call `observe_update` over MCP. The list is
kept in the plugin's own store and read on every request, so a change applies at
once — no restart. The plugin asks the hub for the agents of those groups and
their runs, always as the signed-in caller.

With no group observed, the plugin observes nothing and the work view says so —
that is an empty answer, not an error.

## The three pages

| Page | Console path | Who sees it | What it is |
|---|---|---|---|
| **Live** | `/now` | everyone | The self-updating board of the last 24 hours. |
| **Issues & PRs** | `/work` | everyone | The work view: threads, runs, cost, links to Forgejo. |
| **Settings** | `/settings` | everyone reads, admins edit | The list of AInsel groups the plugin observes. |

Its two slot components add a Forgejo panel to an agent's page and to an
invocation's detail, so a run you reach from the console still names the issue or
pull request it was about.

## Where the documents are

Every page of this site is a markdown file in the repository's `docs/` directory,
and the site is built from it — one source of truth for the console's Docs page
and the published site alike. Add a `- [Title](slug)` line to
`docs/_sidebar.md` and a `slug.md` beside it and the page appears with no
code change.

The repository's own `README.md` holds the short version of this picture.
