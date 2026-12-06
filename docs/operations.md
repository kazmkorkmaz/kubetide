# Operations

## High availability and scale

Run PostgreSQL, a shared cache and two or more backend replicas (the Helm chart's default).

* **Clusters are sharded**: each cluster is read by one replica (rendezvous hashing over the
  live replicas); when a replica disappears its clusters move within seconds.
* **Upgrades run once**: a replica claims a job and heartbeats it. If it dies, another replica
  fails the job and removes its plans — it does not silently resume half an upgrade.
* **Singletons** (batch runner, release checks, audit pruning, startup migration) hold a
  database lease; another replica takes over when it expires.
* **Logs and agent tunnels work across replicas**.

Sizing knobs: `INVENTORY_WORKERS` (concurrent cluster reads per replica),
`INVENTORY_INTERVAL` / `INVENTORY_STATS_INTERVAL` (freshness vs. API load) and
`MAX_CONCURRENT_UPGRADES`. Adding replicas spreads both cluster reads and upgrades.

`GET /api/system` (admin) shows replicas, database, cache and inventory settings.

## Release checks

Kubetide learns available k3s and RKE2 versions in the background, never while someone works
in the UI. **Settings → Release checks**:

| Mode | |
|---|---|
| **Scheduled** | Check every hour, 6 h, 12 h, day or week (one replica does it). |
| **Manual** | Only when an admin presses *Check now*. |
| **Offline** | Never go online. Admins list the available versions per distribution — the versions mirrored in your registry. |

The GitHub API base URL is configurable (GitHub Enterprise or a mirror that serves the same
API), as is a token for higher rate limits. Fetched lists are stored in the database, so
restarts and new replicas do not refetch. Without any data Kubetide falls back to a built-in
list.

## Proxies

**Settings → Outbound proxy** sets the app-wide proxy: URL, username, password and
`NO_PROXY` (hosts, `.domains`, IPs and CIDRs). It applies to release checks, Slack/Teams/webhook
notifications and every cluster whose proxy setting is *global*. When it is off, the
process environment (`HTTPS_PROXY`, `NO_PROXY`) applies.

Each cluster (Settings tab) chooses:

| Proxy mode | |
|---|---|
| *Global setting* | Follow the app-wide proxy and its `NO_PROXY`. |
| *Custom proxy* | Its own proxy URL, credentials and `NO_PROXY` — e.g. a cluster in another data center. |
| *Direct* | Never use a proxy. |

Changing a cluster's proxy reconnects it immediately. Email is sent over SMTP directly and
does not use the HTTP proxy.

## Air-gapped installs

1. Mirror the images: Kubetide backend, frontend and agent; PostgreSQL and Dragonfly if
   bundled; `rancher/system-upgrade-controller`, `rancher/k3s-upgrade` and/or
   `rancher/rke2-upgrade` for every target version.
2. Set release checks to **Offline** and enter the mirrored versions.
3. In the upgrade options, point *upgrade image* and the *SUC manifest base URL* at your
   mirror in the upgrade options.
4. The **offline bundle** page generates download scripts and manifests for air-gapped RKE2 installs.

## Audit log

Every sign-in (successful or not) and every change — including changes a read-only user
attempted and was refused — is recorded with user, role, login source, action, target, HTTP
status, client IP and the request body with secrets masked (passwords, tokens, certificates,
webhook URLs).

**Audit log** (admins) searches by user, action and text, filters failures, and exports CSV.
Retention is set under **Settings** (default 365 days); older events are deleted every six hours.

## Notifications

**Notifications** (admins) sends events to:

| Channel | Configuration |
|---|---|
| Slack | Incoming webhook URL |
| Microsoft Teams | Workflows (Power Automate) webhook URL — Adaptive Card |
| Email | SMTP host/port, STARTTLS / TLS / none, optional login, from, recipients |
| Webhook | URL and optional secret: JSON body signed with HMAC-SHA256 in `X-Kubetide-Signature: sha256=…` |

Each channel picks event types (none = all) and a minimum severity. *Send test* checks a
channel; the last delivery result is shown. Deliveries are retried three times.

| Event | |
|---|---|
| `upgrade.pending_approval` | An upgrade waits for approval |
| `upgrade.started` | An upgrade started |
| `upgrade.completed` | Finished and the cluster is healthy |
| `upgrade.degraded` | Finished but health checks found regressions |
| `upgrade.failed` | Failed or was cancelled |
| `upgrade.rolled_back` | Was rolled back |
| `batch.pending_approval` | A batch waits for approval |
| `batch.wave_paused` | A batch paused before its next wave |
| `batch.completed` / `batch.failed` | A batch finished / stopped on failures |
| `cluster.unreachable` / `cluster.recovered` | A cluster stopped answering (3 failed reads) / answers again |

Verifying a webhook signature:

```python
import hmac, hashlib
expected = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
assert hmac.compare_digest(expected, request.headers["X-Kubetide-Signature"])
```

## Backups

Back up the database (PostgreSQL dump or the SQLite file). It holds cluster credentials,
jobs, settings and the audit trail; the cache holds nothing that cannot be re-read.

## Moving from SQLite to PostgreSQL

Point `DATABASE_URL` at an empty PostgreSQL database and set `MIGRATE_FROM_SQLITE` to the old
SQLite file. On first start Kubetide copies clusters, jobs, logs, batches and registries
across (rows that reference deleted clusters are skipped and counted in the log).
