# Development

## Requirements

* Go 1.22+
* Node.js 20+
* Docker (Compose v2) for the full stack, Keycloak/OpenLDAP and throwaway clusters
* Optional: k3d or kind for test clusters, Helm 3 for the chart

## Run

```bash
make dev          # backend on :8080 (SQLite) + Vite dev server on :5173 (proxies /api and /ws)
make docker-up    # the full stack in Docker: PostgreSQL, Dragonfly, 2 backends, frontend on :8080
make sso-up       # the same plus Keycloak (:8081) and OpenLDAP (:3890) with test users
```

Test clusters: any k3s/RKE2 cluster works. k3d is quickest:

```bash
k3d cluster create dev --servers 1 --agents 2 --image rancher/k3s:v1.30.4-k3s1
```

Kubetide in Docker reaches clusters on the host as `host.docker.internal`.

## Test

```bash
make test         # go vet, Go unit tests, TypeScript type check
make helm-lint
```

Unit tests need no cluster: the upgrade/health/intelligence logic works on plain data, the
store tests use SQLite, the tunnel tests use in-process WebSockets.

## Layout

```
cmd/server            backend entry point: wiring, startup lease, client sync
cmd/agent             in-cluster agent
internal/api          router and HTTP handlers
internal/auth         JWT sessions, roles, LDAP, OIDC, RBAC middleware
internal/audit        audit middleware, action names, secret redaction
internal/batch        multi-cluster waves
internal/config       environment configuration
internal/coord        replicas, leases, rendezvous sharding
internal/health       before/after workload health comparison
internal/intel        upgrade intelligence (readiness, urgency, rollout plan)
internal/inventory    background cluster reads, cache (memory / Redis), backoff
internal/k8s          clients, cluster info, versions and releases, proxies, workload risks
internal/notify       Slack, Teams, email, webhook
internal/preflight    pre-upgrade checks
internal/releases     scheduled/manual/offline release checks
internal/settings     run-time settings stored in the database
internal/store        models, database access, SQLite → PostgreSQL copy
internal/tunnel       agent WebSocket protocol, hub, forwarding
internal/upgrade      engine, system-upgrade-controller plans, options, logs
web/                  React + TypeScript + Tailwind + TanStack Query
charts/kubetide       Helm chart
deploy/dev            development helpers (Keycloak/OpenLDAP profile, extra test clusters)
docs/                 documentation
```

## Conventions

* Decisions read clusters live; lists and dashboards read the inventory.
* Anything a replica does alone (singletons) takes a lease; anything per job claims the job.
* Mutating routes are admin-only by default (`auth.RequireAdminForChanges`); a read-only POST
  must be allow-listed in `auth.IsMutation`.
* Secrets never go into logs or audit details — extend `audit.isSecret` when adding fields.
* User-visible text is plain and specific: say what happened and what to do.
