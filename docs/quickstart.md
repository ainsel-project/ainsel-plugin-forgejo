# Quick Start

Four steps from an empty cluster to the work view showing your agents' runs.
The plugin observes; it creates nothing.

You need an AInsel platform that is already running, a Forgejo instance with an
organisation to work on, and the hand-made agents for it — see
[How the agents are set up](overview#how-the-agents-are-set-up-now) in the
Overview.

## 1. Build the agents in AInsel

If the agents are not there yet, make them by hand in AInsel:

- one **group per Forgejo organisation**;
- a **connector** in the group, with the organisation's **webhook** pointed at it;
- one **refiner, developer and reviewer per repository** — three agents in the
  group whose display names end with `-refiner`, `-developer` or `-reviewer`.
  The plugin reads the role off that suffix and nothing else.

The plugin neither creates nor edits any of this.

## 2. Install the plugin

Helm releases are at `oci://ghcr.io/ainsel-project/charts/forgejo`. The chart
refuses to render without an image digest, because AInsel pins a plugin by digest:

<!-- x-release-please-start-version -->
```bash
helm install forgejo oci://ghcr.io/ainsel-project/charts/forgejo \
  --version 0.5.1 \
  --set image.repository=ghcr.io/ainsel-project/ainsel-plugin-forgejo \
  --set image.digest=sha256:… \
  --set forgejo.baseURL=https://forgejo.example.com
```
<!-- x-release-please-end -->

The digest of a release is printed in that release's workflow job summary.
Releases are signed keyless; the trust config that accepts them lives in AInsel's
own values — [Installation](installation) has both. Every link the plugin shows
is built from `forgejo.baseURL`, so set it to the Forgejo the agents work on.

## 3. Approve the permissions

The plugin declares three, all reads: `invocations:read` (the runs),
`observability:read` (the token metrics behind cost) and `agents:read` (the
agent list the observed groups filter). Approve them at install time or in the
console's permission UI.

## 4. Add the observed groups

Open **Settings** in the console's Forgejo section (admins edit, everyone reads)
and add the groups the agents live in — or call `observe_update` over MCP with
the same list. The names are stored as given (trimmed, deduped, sorted) and read
on every request, so a change applies at once.

A group whose agents are not visible to you is still stored: the answer carries
a **warning** for each name with no visible agent ("typo, or not created yet?"),
not an error. The work view shows the runs of the observed groups you can see,
as you — a group you cannot read contributes nothing rather than failing the
page.

With no group observed the work view says *"no AInsel groups are observed yet —
add groups in the plugin's Settings to see its work"*, which is the plugin being
honest rather than broken.

## Where to go next

- [Installation](installation) — the chart, the signature, the values
- [Work View](work-view) — how runs are matched to issues and pull requests
- [Troubleshooting](troubleshooting) — what to check when nothing arrives
