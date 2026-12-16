# Installation

The plugin ships as one signed container image and one Helm chart, published by the
same tag that bumps the version in `ainsel-plugin.json`. What runs is pinned by
digest, and the signature says who built it.

## Requirements

- **An AInsel platform** with the hub reachable from the namespace plugins are
  installed into. Every read the plugin makes goes to the hub, as the caller.
- **The hand-made agents** the plugin will show — one group per Forgejo
  organisation, a connector with the organisation's webhook, one refiner,
  developer and reviewer per repository, names ending in the role. The plugin
  creates none of them; see [How the agents are set up](overview#how-the-agents-are-set-up-now).
- **A Forgejo address** for `forgejo.baseURL` — every link is built from it.
- **Egress to the hub** from the plugin pod. The chart's NetworkPolicy is
  ingress-only and AInsel restricts no egress, so this works by default; a cluster
  with default-deny egress needs a rule for it.

## Compatibility

`ainsel-plugin.json` is the contract with the hub, and its `pluginApi` field is
that contract's version — not the plugin's own version. Keep the plugin release
and the hub within one another's API level.

<!-- x-release-please-start-version -->

| Plugin version | Plugin API (`pluginApi`) | AInsel platform |
| --- | --- | --- |
| 0.5.0 – 0.3.0 (every release so far) | 1.1 | a hub serving the Plugin API 1.1 contract |

<!-- x-release-please-end -->

A new row belongs here whenever `pluginApi` changes. The exact minimum AInsel
release per row still needs the author's release history — `pluginApi` is what
the hub negotiates, so the contract column cannot drift from the code.

## Install with Helm

<!-- x-release-please-start-version -->
```bash
helm install forgejo oci://ghcr.io/ainsel-project/charts/forgejo \
  --version 0.5.0 \
  --set image.repository=ghcr.io/ainsel-project/ainsel-plugin-forgejo \
  --set image.digest=sha256:… \
  --set forgejo.baseURL=https://forgejo.example.com
```
<!-- x-release-please-end -->

The chart renders four things: the Deployment and its Service, the PVC the store
lives on, a NetworkPolicy admitting only AInsel's own pods, and the
`ainsel.dev/v1alpha1` Plugin resource that registers the plugin with the hub
(turn it off with `plugin.create: false` when that CR is managed elsewhere).

`image.digest` is required — the chart refuses to render without it. AInsel pins a
plugin by digest so a signed release binds to exactly what runs; a mutable tag
would let the image under the signature change. Every value is in
[Configuration](configuration).

## Trusting the signature

AInsel verifies plugin images (`plugins.requireSignature: true`, the default).
Releases are signed **keyless**: the signing identity is the GitHub Actions
workflow's OIDC identity, so there is no private key to hold or rotate. Trust it
in AInsel's own values:

```yaml
plugins:
  signing:
    keyless:
      - issuer: https://token.actions.githubusercontent.com
        subjectRegExp: ^https://github\.com/ainsel-project/ainsel-plugin-forgejo/\.github/workflows/release\.yml@refs/tags/v.*$
```

The subject is a tag ref, deliberately: the tag is the identity installers trust, so
an image built from any other ref does not satisfy it.

For a development build with no signature, set `plugins.requireSignature: false`.

## Permissions

The manifest declares three, all reads: `invocations:read` (the runs),
`observability:read` (the token metrics behind cost) and `agents:read` (the
agent list the observed groups filter). An admin approves them, or the chart
pre-approves them with `plugin.approvedPermissions`.

There is no group grant and no background identity: the plugin has no loop and
writes nothing, and every read — including the observed-groups list itself — is
made **as the signed-in caller**. See [Credentials and Access](credentials).

## After installing

Add the groups the agents live in, on the plugin's **Settings** page (admin
only) or with `observe_update` over MCP. Until then the plugin observes nothing
and the work view says so. See [Quick Start](quickstart).

## Upgrading

Upgrade the chart the way you installed it: pull the new digest, point
`image.digest` at it, `helm upgrade`. The version in `ainsel-plugin.json` is what
the hub shows and what the plugin's API and MCP endpoint report, and release
tooling keeps it, the image tag and the chart version in step — see
[Publishing a Release](release).

The observed-groups list and the event-subject cache live on the persistent
volume and survive the upgrade; a store from the provisioning era's `installs`
table is dropped at start, cleanly.

## Uninstalling

Remove the `Plugin` resource (and the chart with it). That takes the
`plugin-forgejo` MCP server row with it, which the hub maintains. The plugin
created nothing else to remove: the agents, their connector and the webhook
were hand-made and stay yours. The PVC's data — the group list and the subject
cache — goes with the chart unless you keep the volume.

## Development installs

A dev build installs the chart from this checkout, not the released `oci://` chart:

```bash
make image                     # or: docker build -t <registry>/ainsel-plugin-forgejo:dev .
# push it, note the digest of what you pushed, then:
helm upgrade --install forgejo ./chart \
  --set image.repository=<registry>/ainsel-plugin-forgejo \
  --set image.digest=sha256:<digest>
```

With `plugins.requireSignature: false` in AInsel's values. See
[Development](development) for running the plugin and the docs site locally.
