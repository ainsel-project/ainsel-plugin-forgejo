# Architecture

One half lives in the binary: the **read path**. It answers "what did AInsel do
on Forgejo" — it asks the hub about the runs of the agents in the observed
groups and builds links back to the forge. There is no write half: the plugin
creates nothing in AInsel or Forgejo and maintains nothing.

```mermaid
flowchart LR
  F[Forgejo<br/>organisation] -->|webhook| C[Connector<br/>hand-made in AInsel]
  C -->|delivery| H[AInsel hub]
  H -->|trigger match| A[refiner / developer / reviewer<br/>agents, hand-made]
  A -->|forge MCP| F
  A -->|plugin MCP| P[Forgejo plugin<br/>observation only]
  P -->|observed groups| S[(SQLite<br/>/data)]
  P -->|reads agents, runs, cost<br/>as the caller| H
```

## The read path

Which agents count comes from the **observed groups**: the list of AInsel group
names kept in the plugin's store and edited on the Settings page or with
`observe_update`. The list is read on every request, so a change applies at
once. For each request the plugin:

1. reads the hub's **agent list as the caller** — the hub hands back only the
   agents of the groups the caller may read, so a group the caller cannot read
   contributes no agents and its runs are simply absent rather than a failed
   page;
2. filters that list by the observed group **names**;
3. asks the hub for each remaining agent's **runs** since the window, with the
   token metrics where the answer shows cost;
4. reads each run's **subject** — the issue or pull request it was about — from
   the webhook event behind it, caching it in `event_subjects` so an event is
   fetched at most once;
5. reads the **role** off the agent's display-name suffix (`-refiner`,
   `-developer`, `-reviewer`); an agent without such a suffix keeps its runs
   with an empty role;
6. dedupes by invocation id, groups the runs into threads, and builds every
   link from the one `FORGEJO_BASE_URL`.

Nothing in the plugin stores run data. Every hub read is made **as the caller**,
so what a caller sees is what that caller's credential lets the hub show, and a
request with no credential is refused rather than answered from the plugin's own
identity.

The work view's grouping rules (which pull request belongs to which issue, what
counts as needing attention) are documented in [Work View](work-view).

## What the plugin does not do

It does not create agents, bot accounts, teams, images, personas, connectors,
MCP rows or triggers; it does not write to Forgejo; it does not reconcile
anything — there is no loop and no background identity to grant. The agents it
shows are hand-made in AInsel: one group per Forgejo organisation, a connector
with the organisation's webhook, one refiner, developer and reviewer per
repository, names ending in the role. See
[How the agents are set up](overview#how-the-agents-are-set-up-now).

## State on disk

The pod runs with a read-only root filesystem; `/data` is the one place it may
write, and it is a SQLite database with two things on it:

- **the observed groups** (`observed_groups`) — the list an admin sets in the
  console or with `observe_update`;
- **the event-subject cache** (`event_subjects`) — webhook events already read,
  so a run's subject costs one hub read.

The provisioning-era `installs` table is dropped when the store opens — a store
from an older version starts cleanly, cache and groups intact. Lose the volume
and the plugin forgets the group list (set it again) and re-reads its events;
nothing else is lost.

## The manifest

`ainsel-plugin.json` is the contract with the hub: the UI entry and its three
pages (`/now`, `/work`, `/settings`) and two slots, the API base path, the MCP
path and each tool's audience, the three permissions, and the plugin API level
(`pluginApi: 1.1`). The binary checks at start that the paths the manifest
declares are the paths the server actually mounts, and refuses to start if they
are not — a rename that moved one and not the other would otherwise leave a
plugin that starts Ready and answers nothing.

The same manifest is checked from the other side: `internal/api/routes.go`
`Routes()` is the single source of the API's routes, and a parity test fails
when a route has no MCP tool. Every API route has an MCP tool.
