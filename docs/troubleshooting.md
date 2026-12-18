# Troubleshooting

Symptom first, then what to check, in the order that pays off fastest. Where the plugin
answers with a message, the message is quoted as it arrives.

## The work view says no groups are observed

*"no AInsel groups are observed yet — add groups in the plugin's Settings to see its
work"* means the observed-groups list is empty — an honest empty answer, not an error.
Add the groups the agents live in on **Settings** (admin only), or with `observe_update`.

## Nothing appears in the work view or the Live board

The board is the hub's record of runs, read as you.

1. **Are the groups observed, and do you see their agents?** Reads go to the hub as the
   caller, and the agent list is filtered by the observed group names. A run filed
   under a group you are not allowed to read is not missing; it is not yours to see.
   Check in AInsel's own run list. An observed group whose agents you cannot see
   contributes nothing rather than failing the page.
2. **Did the agents ever run?** The plugin shows runs the hub recorded. If the
   hand-made agents have not been woken by a Forgejo event, there is nothing to
   show. Check the group's connector and webhook in AInsel.
3. **Is `HUB_URL` set?** With no hub to reach, the work routes say so rather than reporting
   no work. A standalone plugin has no runs to show.
4. **Old window?** `since` defaults to 30 days on MCP and to the page's own window in the
   console. Widen it before doubting the data.

## An agent shows up without a role

The role is the **suffix of the agent's display name**: a name ending in
`-refiner`, `-developer` or `-reviewer` plays that role, and any other name plays
none. Rename the agent to end with its role suffix, or leave it: an agent without
a suffix keeps its runs, shown with an empty role, and never disappears.

## A group was saved with a warning

*"no agents visible in group … (typo, or not created yet?)"* is not a refusal —
the group is observed either way. The warning comes from the agent list read
as you: either the name is a typo, or the group exists but holds no agent you
can see. Fix the name with another `observe_update` (or another save on Settings;
the list is replaced whole) once the agents exist.

## Saving the observed groups is refused

- **`admin only` (403)** — `PUT /api/observe` and `observe_update` need a signed-in
  **admin user**, on HTTP and over MCP alike. Nothing is stored. Non-admins see
  the list read-only on the Settings page.
- **`hub not configured` (503)** — `PUT /api/observe` reads the agent list to answer
  its warnings, and with no hub there is nothing to read. Set `hub.url`.

## An agent never answers

That is the hand-made agent's business, not the plugin's — the plugin only reads
what the hub recorded. Check in AInsel: is the connector receiving the
organisation's webhook, does a trigger or mention rule exist for the agent, is
the agent's role image and forge MCP server wired? The plugin cannot fix any of
it, by design.

## A console edit of an agent is refused with 409

Not the plugin: those resources are stamped `managedBy` by whatever created them
(the provisioning era's wizard, or the console itself). The observation-only
plugin creates nothing and edits nothing, so this has nothing to do with it.

## A route answers 401 or 403

- **`missing credential` (401)** — the call did not arrive through the hub's proxy. That is
  by design: a background read would see work nobody asked for. Call the
  hub's `/plugins/forgejo/api/…`, not the pod.
- **`admin only` (403)** — only `PUT /api/observe` needs more than a caller. The
  work routes need no more than one.

## The plugin will not start, or starts and is not Ready

- **`image digest is required`** — the chart refuses to render without `image.digest`, because
  AInsel pins a plugin by digest. A tag is not a substitute: a signed release has to bind to
  exactly what runs.
- **The image is rejected by verification** — AInsel requires a signature
  (`plugins.requireSignature`, default true). The trust config has to name the release
  workflow's OIDC identity; see [Installation](installation).
- **The manifest and the routes disagree** — the binary checks at start that the API base
  path, MCP path and UI entry in `ainsel-plugin.json` are the paths the server
  mounts, and refuses to start when they are not. The error names the field on both sides.
  This is a build fault, not a configuration one.
- **`/data` is not writable** — the pod runs with a read-only root filesystem; the PVC is the
  only place the plugin may write. Without it the stores cannot open.

## Cost or duration reads "—"

The hub's cost series covers about seven days. A run older than that has no cost line, and
the work view says "—" rather than showing a number it does not have. Same for a run that
never finished: time is what a run cost the moment it stopped.

## Links point at the wrong Forgejo

Every link is built from the one `FORGEJO_BASE_URL` (`forgejo.baseURL` in the
chart). If links point at the wrong instance, set the value to the Forgejo the
agents work on and restart the pod.

## Where to go next

- [Quick Start](quickstart) — building the agents, adding the groups
- [Credentials and Access](credentials) — who acts for what
- [Installation](installation) — digests, signatures, uninstalling
