# Kubetide

**Upgrade fleets of k3s and RKE2 clusters — safely, in waves, with approvals and a clear picture of what is ready.**

Kubetide is a self-hosted web portal for platform teams that run many [k3s](https://k3s.io) and
[RKE2](https://docs.rke2.io) clusters. It drives upgrades through Rancher's
[system-upgrade-controller](https://github.com/rancher/system-upgrade-controller), puts an
approval step in front of every change, rolls versions out across the fleet in waves
(dev → staging → prod), checks cluster health before and after, and tells you which cluster
should be upgraded next — and what might break.

> "A rising tide lifts all ships." — Kubetide keeps the whole fleet on supported Kubernetes.

## Features

| | |
|---|---|
| **Fleet inventory** | Versions, nodes, workloads and health of every cluster, refreshed in the background; live reads before every decision. |
| **Safe upgrades** | system-upgrade-controller plans, control plane first, then workers; cordon/drain, concurrency, canary; pre-flight checks; logs streamed live. |
| **Approvals** | Every upgrade and batch waits for an admin's approval. |
| **Batch upgrades** | Many clusters in waves, with stop-on-failure, manual or automatic wave advance and a parallelism limit. |
| **Health validation** | Before/after comparison: an upgrade that leaves workloads broken is reported as degraded or failed. |
| **Stop on failure** | A failed or cancelled upgrade deletes its plans immediately, so no further node is touched. |
| **Upgrade intelligence** | Readiness per cluster (ready / caution / blocked), the next version, out-of-support detection, urgency ranking, workloads at risk during a drain, a suggested rollout order and a stop/recovery plan. |
| **Login** | Local accounts, **LDAP / Active Directory** and **OpenID Connect** (Keycloak, Entra ID, Okta, …) with group → role mapping. |
| **Roles** | `admin` changes things; `readonly` sees everything and changes nothing. |
| **Audit log** | Every sign-in and change — who, what, when, from where, allowed or refused — searchable and exportable as CSV. |
| **Notifications** | Slack, Microsoft Teams, email (SMTP) and signed webhooks, filtered by event and severity. |
| **Air-gapped & proxies** | Scheduled, manual or offline release checks; app-wide and per-cluster HTTP proxies with credentials and `NO_PROXY`. |
| **Agent mode** | Clusters Kubetide cannot reach (NAT, firewalls, edge) connect out to Kubetide through a small agent. |
| **Scales out** | PostgreSQL, several replicas with leases and cluster sharding, shared cache (Dragonfly/Redis). |

Supported upgrade targets: **k3s** and **RKE2** (via system-upgrade-controller). Other
distributions are shown in the inventory but not upgraded. Clusters provisioned by Rancher are
left to Rancher.

## Quick start

### Docker Compose

```bash
git clone https://github.com/kubetide/kubetide.git
cd kubetide
docker compose up -d --build
```

Open <http://localhost:8080> and sign in as `admin` / `admin` — then change `ADMIN_PASS` and
`JWT_SECRET` in `docker-compose.yml`. The stack runs PostgreSQL, Dragonfly and two backend
replicas.

Try LDAP and Keycloak logins with test users:

```bash
make sso-up      # Keycloak on :8081, OpenLDAP on :3890 — users in deploy/dev/sso/docker-compose.sso.yml
```

Just want to look around? `docker compose -f docker-compose.demo.yml up -d --build` starts
Kubetide with two k3s clusters already added — see [docs/frontend-dev.md](docs/frontend-dev.md).

### Kubernetes (Helm)

```bash
helm install kubetide ./charts/kubetide -n kubetide --create-namespace \
  --set publicURL=https://kubetide.example.com \
  --set ingress.enabled=true --set ingress.hosts[0].host=kubetide.example.com

kubectl -n kubetide get secret kubetide-secrets -o jsonpath='{.data.admin-password}' | base64 -d
```

LDAP, OIDC, the bundled PostgreSQL and Dragonfly are switched on and off in
[values.yaml](charts/kubetide/values.yaml) — see [docs/helm.md](docs/helm.md).

### Add a cluster

Create a service account with cluster-admin rights in the cluster and register its token:

```bash
kubectl -n kube-system create serviceaccount kubetide
kubectl create clusterrolebinding kubetide --clusterrole=cluster-admin --serviceaccount=kube-system:kubetide
kubectl -n kube-system create token kubetide --duration=8760h
```

In Kubetide: **Clusters → Add cluster**, paste the API endpoint, the token and (optionally) the
CA certificate. If Kubetide cannot reach the API server, choose **Agent** instead and apply the
manifest it shows ([docs/agent-mode.md](docs/agent-mode.md)).

## Documentation

| | |
|---|---|
| [Architecture](docs/architecture.md) | Components, how an upgrade runs, data and caching |
| [Configuration](docs/configuration.md) | Every environment variable |
| [Authentication & roles](docs/authentication.md) | Local, LDAP/AD, OIDC (Keycloak, Entra ID, Okta), group mapping |
| [Helm chart](docs/helm.md) | Installing on Kubernetes, feature toggles, external database/cache |
| [Upgrades](docs/upgrades.md) | Single and batch upgrades, approvals, health checks, stopping and recovery |
| [Upgrade intelligence](docs/intelligence.md) | How readiness, urgency, risks and the rollout plan are computed |
| [Operations](docs/operations.md) | High availability, air-gapped installs, proxies, audit, notifications |
| [Agent mode](docs/agent-mode.md) | Managing clusters behind NAT and firewalls |
| [Development](docs/development.md) | Building, testing, project layout |
| [Frontend development](docs/frontend-dev.md) | Demo stack with two clusters, UI hot reload |

## Security

Kubetide holds credentials that can administer your clusters — treat it like the clusters
themselves. Read [SECURITY.md](SECURITY.md) for the hardening checklist and how to report a
vulnerability.

## Contributing

Issues and pull requests are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache License 2.0](LICENSE)
