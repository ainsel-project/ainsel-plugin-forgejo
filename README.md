# AInsel Forgejo Plugin

Shows what AInsel agents did and are doing on Forgejo — repo → issue → PR → runs, with time, cost and links straight to Forgejo.

The plugin **observes only**. It creates no agents, bots, teams, personas, connectors or triggers, and it writes nothing to Forgejo. The agents it shows are hand-made in AInsel — one group per Forgejo organisation, one refiner, developer and reviewer per repository, each agent's display name ending in its role (`-refiner`, `-developer`, `-reviewer`). The plugin shows the work of the agents in the AInsel **groups you list on its Settings page** (or over MCP with `observe_update`), reading the hub as the signed-in caller.

Documentation lives in [`docs/`](docs/) and is published at **[ainsel-project.github.io/ainsel-plugin-forgejo](https://ainsel-project.github.io/ainsel-plugin-forgejo/)** — start at [Overview](docs/overview.md) for what the plugin is, or [Quick Start](docs/quickstart.md) to get it running.

## Quick start

1. Build the hand-made agents in AInsel: one group per Forgejo organisation, a connector with the organisation's webhook, and a refiner, a developer and a reviewer per repository. The agent's display name carries the role as its suffix (`…-refiner`).
2. Install the plugin with Helm, with a pinned image digest, and set `forgejo.baseURL` to your Forgejo (see [Installation](docs/installation.md)).
3. Approve the 3 declared permissions: `invocations:read`, `observability:read`, `agents:read`.
4. Add the groups to the plugin's **Settings** page (admin only), or call `observe_update` over MCP.
5. Open **Issues & PRs** and watch the agents' runs.

## Pages

The plugin contributes three pages to the AInsel console, plus panels on an agent's page and an invocation's detail:

- **Live** (`/now`) — a self-updating board of the last 24 hours: agents working, running and waiting counts, an hour-by-hour activity strip, agent time by role, and queues of what is waiting, working and just finished.
- **Issues & PRs** (`/work`) — the work view: repositories, issues, pull requests and their runs, with cost, duration and links to Forgejo. Click a row to open its runs and totals.
- **Settings** (`/settings`) — the list of AInsel groups the plugin observes. Admins edit it; everyone else reads it.

Older bookmarks such as `/setup` render a not-found page: the setup wizard is gone.

## MCP tools

Seven tools, one per API route — the rule is that **every API route has an MCP tool**, so anything the UI can call an agent or operator can call over MCP with the same parameters and the same answer. Six are reads (`list_now`, `list_work`, `get_work_item`, `get_agent_work`, `get_invocation_work`, `observe_get`); `observe_update` replaces the observed-groups list and is admin-only. Operators reach them as `forgejo_list_work` and the like; agents reach them by their bare names. See [`docs/mcp-tools.md`](docs/mcp-tools.md).

## Compatibility

`ainsel-plugin.json` is the contract with the hub, and its `pluginApi` field is
that contract's version — not the plugin's own version. Keep the plugin release
and the hub within one another's API level.

<!-- x-release-please-start-version -->

| Plugin version | Plugin API (`pluginApi`) | AInsel platform |
| --- | --- | --- |
| 0.4.0 – 0.3.0 (every release so far) | 1.1 | a hub serving the Plugin API 1.1 contract |

<!-- x-release-please-end -->

A new row belongs here whenever `pluginApi` changes. The exact minimum AInsel
release per row still needs the author's release history — `pluginApi` is what
the hub negotiates, so the contract column cannot drift from the code.

## Installation

Helm releases are at `oci://ghcr.io/ainsel-project/charts/forgejo`. A release is created with every tag `v*` pushed to this repo; the release workflow builds, signs and charts the image, and prints the digest to the job summary.

Install with a pinned image digest (required; mutable tags are rejected):

<!-- x-release-please-start-version -->
```bash
helm install forgejo oci://ghcr.io/ainsel-project/charts/forgejo \
  --version 0.4.0 \
  --set image.repository=ghcr.io/ainsel-project/ainsel-plugin-forgejo \
  --set image.digest=sha256:… \
  --set forgejo.baseURL=https://forgejo.example.com
```
<!-- x-release-please-end -->

The plugin requires AInsel's `plugins.requireSignature: true` (the default) and trusts releases signed with the keyless identity from the GitHub Actions workflow:

```yaml
plugins:
  signing:
    keyless:
      - issuer: https://token.actions.githubusercontent.com
        subjectRegExp: ^https://github\.com/ainsel-project/ainsel-plugin-forgejo/\.github/workflows/release\.yml@refs/tags/v.*$
```

For development without a signature, set `plugins.requireSignature: false`.

## Permissions

The plugin declares 3 permissions, all reads: `invocations:read` (the runs), `observability:read` (the token metrics behind cost) and `agents:read` (the agent list the observed groups filter). Approve them during installation or later via AInsel's permission UI.

## Configuration

The plugin chart accepts these values:

- `forgejo.baseURL` — the root URL of your Forgejo instance; every issue, PR and repository link is built from it (`FORGEJO_BASE_URL`).
- `hub.url` — where the plugin reaches the AInsel hub (default `http://hub:8080`). Set to empty to run the plugin standalone (hub calls are disabled).
- `plugin.approvedPermissions` — an array of permission names to pre-approve without an admin granting them one by one.
- `persistence` — the store. The pod runs with a read-only root filesystem, so the volume mounted at `/data` is the one place it may write; it keeps the observed-groups list and the event-subject cache across a restart.

See [`chart/values.yaml`](chart/values.yaml) for all values.

## Development

For local testing with `plugins.requireSignature: false`:

1. Build the image: `make image` or `docker build -t ghcr.io/ainsel-project/ainsel-plugin-forgejo:dev .`
2. Push it to a registry the cluster can reach, or load it directly if using kind/minikube, and note the digest of the image you pushed.
3. Install the chart from this checkout — the released `oci://` chart is for releases, a dev build installs `./chart`:

   ```bash
   helm upgrade --install forgejo ./chart \
     --set image.repository=<your registry>/ainsel-plugin-forgejo \
     --set image.digest=sha256:<digest of the image you pushed>
   ```

Then set `plugins.requireSignature: false` in AInsel's values and reconcile the plugin.

Documentation is `docs/` — markdown, with `docs/_sidebar.md` driving the navigation. The site that publishes it is `docs-site/`: `pnpm install && pnpm dev` there serves the same files at <http://localhost:5174/ainsel-plugin-forgejo/>. See [`docs-site/README.md`](docs-site/README.md).

## References

The published documentation is built from [`docs/`](docs/) — see [`docs-site/README.md`](docs-site/README.md) for how the site is built and deployed.

- [Plugin Reference](https://github.com/ainsel-project/ainsel/blob/main/docs/plugin-reference.md) — the manifest and hub contract.
- [Author Guide](https://github.com/ainsel-project/ainsel/blob/main/docs/writing-a-plugin.md) — building a plugin from scratch.
- [Template](https://github.com/ainsel-project/ainsel-plugin-template) — the starting point for new AInsel plugins.
- [`docs/overview.md`](docs/overview.md) — what the plugin gives you, and how the agents are set up.
- [`docs/architecture.md`](docs/architecture.md) — the read path, the store, and who owns what.
- [`docs/work-view.md`](docs/work-view.md) — how runs are matched to issues and pull requests.
- [`docs/troubleshooting.md`](docs/troubleshooting.md) — when nothing arrives, or a group is not observed.

## Still open

- **Durable run subject** — Events older than AInsel's retention window drop from the work view, and their runs lose the subject context. A permanent subject link and fallback mechanism are planned in [AInsel addition 2](https://github.com/ainsel-project/ainsel/issues).
- **Per-run cost beyond 7 days** — AInsel's token metrics API only reaches back 7 days, so runs older than that show "—" (unknown cost) instead of a figure. See [template issue #11](https://github.com/ainsel-project/ainsel-plugin-template/issues/11).
- **Manifest as a Go module** — The manifest package is vendored from AInsel main. Tracked in [template issue #7](https://github.com/ainsel-project/ainsel-plugin-template/issues/7); will be published as a module when AInsel's shared APIs stabilize.
