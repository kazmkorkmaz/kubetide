# Upgrade intelligence

**Intelligence** (and the *Readiness* tab of each cluster) answers, for the whole fleet:

* Which clusters are ready to upgrade — and what blocks the others?
* Which version can each cluster go to next? How far behind is it? Is it still supported?
* Which clusters have critical problems?
* Which cluster should be upgraded first?
* Which workloads are at risk while nodes are drained?
* How does a failing upgrade stop, and how do you recover?

It is computed from the inventory Kubetide already keeps (no extra load on clusters) and
updates continuously. It recommends; it never starts anything by itself.

## Readiness

| State | Meaning |
|---|---|
| **Ready** | No findings that make an upgrade risky. |
| **Caution** | Can be upgraded, but read the warnings first. |
| **Blocked** | A critical finding must be fixed first. |
| **Up to date** | Nothing newer to go to. |
| **Not upgradable** | Not k3s/RKE2, or managed by Rancher. |
| **Unknown** | Not observed yet. |

### Findings

| Finding | Severity |
|---|---|
| Cluster unreachable | critical |
| Node(s) not Ready | critical |
| kube-system pods failing now (crash loop, image pull, unschedulable) | critical |
| PodDisruptionBudget allows 0 disruptions — drains would hang | critical |
| An upgrade is already running | critical |
| kube-system pods restarted often (running now) | warning |
| Nodes on different versions | warning |
| Last upgrade failed / left regressions | warning |
| Pods without a controller (deleted for good by a drain) | warning |
| Single-replica workloads (down while their node drains) | warning |
| Node memory/disk/PID pressure | warning |
| Single-node cluster | warning |
| Inventory data is old | warning |
| No release list (run a release check or add versions) | warning |
| system-upgrade-controller not installed (installed on first upgrade) | info |

*Out of support* is shown and raises urgency, but does not make the upgrade itself riskier.

## Next version

The recommended target is the newest patch of the **next minor** (or of the current minor
when already on the latest minor), because Kubernetes supports one minor step per upgrade.
*Hops to latest* is how many upgrades it takes to reach the newest stable minor.

A cluster is **out of support** when it runs a minor older than the three newest upstream
minors.

Release data comes from scheduled checks, a manual check or the offline version list — see
[operations.md](operations.md#release-checks).

## Urgency

Clusters are listed most urgent first:

* out of support: +50, and +5 per minor behind
* otherwise +15 per minor behind
* a newer patch of the current minor: +10 (bug and security fixes)

## Workload risks

Collected in the stats tier (every few minutes), top 50 per cluster:

| Risk | Why it matters during a rolling upgrade |
|---|---|
| PDB blocks drain | The drain waits until the phase times out. |
| Bare pod | Nothing recreates it after the drain deletes it. |
| Single replica | Unavailable while its node is drained. |
| Local storage (emptyDir, hostPath) | Data is lost / the pod is tied to one node. |
| Not ready | A workload already below its desired replicas. |

## Rollout plan

Ready and caution clusters are grouped into waves by environment:

1. **Development**
2. **Staging**
3. **Production canary** — the smallest ready production cluster, alone
4. **Production** — the rest

Within a wave, ready clusters come before caution ones, smaller before larger. Blocked
clusters are left out and listed. **Create batch from this plan** opens a new batch with these
waves preselected.

The environment comes from the cluster's *Environment* setting; when it is not set it is
guessed from the name (`prod`, `prd`, `live` → production; `stag`, `uat`, `qa`, `test` →
staging; `dev`, `lab`, `sandbox`, `edge`, `local` → development). Unknown names count as
production.

## Stop plan

For every cluster Kubetide shows:

* the recommended strategy (canary for 3+ nodes), stop on failure, health check and fail on
  regression;
* what to do **before**: an etcd snapshot command for the distribution, application backups,
  PDBs to fix, a lower environment first for production;
* what Kubetide does **on failure** (plans deleted, later waves skipped, regressions fail the
  job, cordoned nodes listed);
* how to **recover** (fix and rerun to the same version; roll back a patch upgrade;
  restore the snapshot for a minor upgrade).

## API

```
GET /api/intelligence                    # fleet report
GET /api/clusters/{id}/intelligence      # one cluster
```
