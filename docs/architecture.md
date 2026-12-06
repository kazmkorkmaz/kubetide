# Architecture

```
                 browser ──► frontend (nginx: React app, proxies /api and /ws)
                                  │
                                  ▼
              ┌─────────────── backend replicas (Go) ───────────────┐
              │  API · auth/RBAC · audit · upgrade engine · batches  │
              │  inventory · intelligence · notifications · releases │
              └──────┬─────────────────┬───────────────────┬────────┘
                     │                 │                   │
               PostgreSQL         Dragonfly/Redis      managed clusters
           (state, leases,      (shared inventory     ├─ direct: API server + token
            jobs, logs, audit)       cache)           └─ agent: WebSocket tunnel from
                                                         an in-cluster agent
```

## Components

| Component | Role |
|---|---|
| **frontend** | nginx serving the React app; proxies `/api`, `/ws` and the agent WebSocket to the backend. Stateless. |
| **backend** | Everything else. Stateless apart from the database: any number of replicas. |
| **database** | PostgreSQL for production and several replicas; SQLite for a single-replica install. |
| **cache** | Optional Redis-protocol cache (Dragonfly, Redis, Valkey) shared by the replicas. Without it each replica caches in memory. |
| **agent** | Optional, runs in a managed cluster that Kubetide cannot reach and connects out to Kubetide. |

Kubetide never runs anything permanently in managed clusters except, during upgrades,
[system-upgrade-controller](https://github.com/rancher/system-upgrade-controller) (installed
on first use if missing) and its `Plan` objects.

## How an upgrade runs

1. **Request** — an admin picks a cluster and a target version (or a batch of clusters). The
   backend re-reads the cluster live, runs pre-flight checks (nodes ready, failing pods, PDBs,
   etcd, certificates, Rancher management…) and stores a job in `pending_approval`.
2. **Approval** — an admin approves or rejects. Notifications go out for both steps.
3. **Execution** — a replica claims the job (row-level claim + heartbeat, so a job runs once
   even with many replicas), snapshots workload health, ensures system-upgrade-controller and
   applies two `Plan`s: control-plane nodes first, then workers, with the chosen concurrency,
   cordon/drain and tolerations. Each phase ends only when every node runs the target version
   and is `Ready`.
4. **Validation** — the health snapshot is taken again and compared. Workloads that were fine
   before and are broken after mark the job `degraded` — or `failed`, if *fail on regression*
   is set.
5. **Stop** — on failure, timeout or cancel the job's plans are deleted at once, so the
   controller upgrades no further node; cordoned nodes are listed in the log.

Batches run the same jobs wave by wave; a failed or degraded cluster stops the batch when
*stop on failure* is set.

## Inventory and freshness

Lists and dashboards read from a background **inventory** — never directly from clusters:

* *info tier* (default every 30 s): nodes, versions, Rancher state — a cheap read.
* *stats tier* (default every 5 min): pods, workloads, events, metrics, workload risks.
* Failing clusters back off exponentially (up to 5 min) and raise `cluster.unreachable`.

Anything that leads to a change — pre-flight, creating an upgrade, approving, the health check —
reads the cluster **live**. The cache is for display only.

With several replicas, clusters are sharded across replicas by rendezvous hashing, so each
cluster is read by one replica; results are shared through the cache.

## Coordination between replicas

All coordination goes through the database:

* **replica registry** — heartbeats; dead replicas disappear after 30 s.
* **leases** — one replica at a time runs singletons: startup migration, batch runner,
  release checks, audit pruning.
* **job claims** — a job belongs to the replica that claimed it; if that replica stops
  heartbeating, the job is failed and its plans are removed by another replica.
* **logs** — written to the database; WebSocket streams on any replica see every line.
* **agent tunnels** — an agent is connected to one replica; others forward its requests there.

## Data

| Table | Holds |
|---|---|
| `clusters` | endpoint, credentials (token, CA), mode, environment, proxy |
| `upgrade_jobs`, `upgrade_logs` | jobs, options, health reports, log lines |
| `upgrade_batches`, `upgrade_batch_items` | batch waves and per-cluster state |
| `registries` | registry mirrors used for image pre-checks |
| `settings` | proxy, release-check and audit settings |
| `audit_events` | audit trail |
| `notification_channels` | Slack/Teams/email/webhook destinations |
| `replicas`, `leases`, `agent_sessions` | coordination |

Credentials are stored as given. Protect the database (encryption at rest, backups, access)
like the clusters themselves — see [SECURITY.md](../SECURITY.md).
