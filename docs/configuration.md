# Configuration

Two layers of configuration, and they do not overlap. The **chart** configures the
running plugin — image, hub address, storage, who may reach it. The **observed
groups** configure what the plugin observes, and those are edited in the console
(Settings page) or over MCP (`observe_update`), never in YAML.

## Chart values

From `chart/values.yaml`:

| Key | Default | What it does |
|---|---|---|
| `image.repository` | `ghcr.io/ainsel-project/ainsel-plugin-forgejo` | The image to run. |
| `image.digest` | `""` | **Required.** `sha256:…` of the release image. The chart refuses to render without it: AInsel pins a plugin by digest, so a signed release binds to exactly what runs. |
| `service.port` | `8080` | One number for the container port, `$PORT`, the Service port and the NetworkPolicy's allowed port. The hub's port is a different one and lives in `hub.url`. |
| `hub.url` | `http://hub:8080` | Where the plugin reaches the hub, as `$HUB_URL`. The hub's Service name and port in AInsel's namespace — plugins are installed there. Empty leaves hub calls disabled, so the plugin runs standalone. |
| `forgejo.baseURL` | `""` | The Forgejo instance this plugin talks about, as `$FORGEJO_BASE_URL`. Every issue, PR and repository link is built from it. |
| `persistence.enabled` | `true` | The PVC the store lives on — the observed groups and the event-subject cache. The pod runs with a read-only root filesystem, so this volume is the only place it may write. |
| `persistence.size` | `1Gi` | Its size. |
| `persistence.storageClass` | `""` | The StorageClass to ask for. Empty uses the cluster default. |
| `plugin.create` | `true` | Whether to render the `ainsel.dev/v1alpha1` Plugin resource. Turn it off when that CR is managed elsewhere (GitOps, an app-of-apps). |
| `plugin.disabled` | `false` | Registers the plugin in a disabled state. |
| `plugin.approvedPermissions` | the three reads | Permissions granted without an admin approving each one: `invocations:read`, `observability:read`, `agents:read`. |
| `plugin.groupAccess` | `[]` | Left over from the provisioning era: group ids for a background identity the observation-only plugin does not have. Every read is made as the caller, so this value changes nothing the plugin does. |
| `networkPolicy.enabled` | `true` | Whether to restrict ingress at all. |
| `networkPolicy.allowFrom` | hub, event-gateway-operator | Which pod labels may reach the service port. |
| `resources.requests` | 10m / 32Mi | Requests. |
| `resources.limits.memory` | 128Mi | Memory limit. |

Render tests pin the load-bearing couplings — that `image.digest` is required, and that
one `service.port` really does drive all four places — in `chart/tests/render_test.sh`
(`make chart-lint`).

### Why nothing else may reach the pod

A pod that reached the plugin directly would bypass the hub's authentication, its
permission checks and its group filtering. So the NetworkPolicy admits exactly the two
label sets AInsel uses for plugin traffic — the hub and the event-gateway operator — and
every other caller, browser included, goes through the hub proxy. That is also why no
Ingress is rendered: there is nothing here for a browser to talk to directly.

### Egress

The chart's NetworkPolicy is ingress-only and AInsel restricts no egress, so the plugin
reaches Forgejo by default. A cluster with default-deny egress needs a rule for it — this
is the one network fact the chart does not express.

## Environment variables

The container reads four, all set by the chart:

| Variable | Set by | Meaning |
|---|---|---|
| `PORT` | `service.port` | The port to listen on. |
| `HUB_URL` | `hub.url` | The hub to talk to. Unset or empty means there is no hub: the work routes say so rather than reporting no work. |
| `DATA_DIR` | `/data` | Where the SQLite stores live. |
| `FORGEJO_BASE_URL` | `forgejo.baseURL` | The Forgejo address every link is built from. |

## What is not in the chart

The observed groups. They live in the plugin's store on the data volume, edited
on the Settings page and with `observe_update` — a Helm value cannot reach a
running plugin's list, and the list is an admin's to change, so it survives an
upgrade and is not in a values file. An empty list means the plugin observes
nothing, and the work view says so.

## Where to go next

- [Installation](installation) — installing, trusting the signature, uninstalling
- [Architecture](architecture) — the store behind the observed groups
