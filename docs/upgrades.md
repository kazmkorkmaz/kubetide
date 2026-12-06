# Upgrades

Kubetide upgrades **k3s** and **RKE2** clusters through Rancher's
[system-upgrade-controller](https://github.com/rancher/system-upgrade-controller) (SUC). If the
controller is missing, Kubetide installs it on the first upgrade (version and manifest URL are
options, so a mirror works in air-gapped networks).

## Single cluster

1. **Clusters → cluster → Upgrade.** Kubetide shows the versions the cluster can go to: patch
   releases of the current minor and the next minor. Kubernetes supports one minor step at a
   time; *Upgrade path* plans longer journeys step by step.
2. **Pre-flight** runs against the live cluster: all nodes ready, no critical pod failures,
   PodDisruptionBudgets that would block drains, system-upgrade-controller, etcd health, API
   server certificate expiry, privileged node access, Rancher management.
3. **Options** — defaults are safe; the important ones:

   | Option | |
   |---|---|
   | Strategy | `rolling`, or `canary` (one node first, the rest only after it is healthy) |
   | Server / agent concurrency | Nodes upgraded at the same time per phase |
   | Cordon, drain servers, drain agents | With drain options: ignore DaemonSets, delete emptyDir data, timeouts, grace period, pod selector |
   | Timeouts | Per phase; the job fails after them |
   | Tolerations / node selector | Which nodes the upgrade jobs may run on |
   | Health check | Compare nodes and workloads before and after |
   | Fail on regression | Fail the job if workloads that were healthy are broken afterwards |

   The *Manifests* tab shows the exact `Plan` objects that will be applied.
4. The job waits in **pending approval** until an admin approves (or rejects) it.
5. During the upgrade the log streams live: control-plane nodes first, then workers; every
   node is verified (`plan` hash applied, kubelet on the target version, `Ready`).

## Batch upgrades

**Batch upgrades → New batch** upgrades many clusters in waves.

* Clusters are grouped into waves; by default dev/test names go first, staging second,
  everything else last — or take the waves straight from the
  [intelligence](intelligence.md) rollout plan.
* **Max parallel**: how many clusters of a wave upgrade at once (0 = the whole wave).
* **Wave approval**: *manual* pauses before each next wave; *auto* continues.
* **Stop on failure**: a failed or degraded cluster stops the batch; later waves are skipped.
* The whole batch needs one approval to start.

## Health validation

With *health check* on, Kubetide snapshots the cluster before the upgrade (nodes, Deployments,
StatefulSets, DaemonSets, pods) and again after, giving workloads time to recover
(*health timeout*). Problems that existed before are ignored; only regressions count.

| Result | Job status |
|---|---|
| Nothing broke | `completed` |
| Regressions, *fail on regression* off | `completed`, health `degraded` |
| Regressions, *fail on regression* on | `failed` |

## When something goes wrong

* **Failure, timeout or cancel** — Kubetide deletes the job's `Plan`s at once, so the
  controller upgrades no further node. Nodes that were already upgraded keep the new version.
  Nodes left cordoned are named in the log, with the `kubectl uncordon` command.
* **A replica dies mid-upgrade** — another replica notices the missing heartbeat, fails the
  job and removes its plans.
* **Batches** stop according to *stop on failure*.
* **Roll back** (upgrade page) re-applies the previous version through SUC. This is reliable
  for patch upgrades within a minor. Kubernetes does not support going back a minor version:
  restore an etcd snapshot taken before the upgrade instead
  (`k3s|rke2 etcd-snapshot save`, then `server --cluster-reset --cluster-reset-restore-path=…`).

Take an etcd snapshot before production upgrades — the intelligence page lists the exact
commands per cluster.

## What Kubetide will not upgrade

* Distributions other than k3s and RKE2 (shown read-only).
* Clusters provisioned by Rancher — upgrade those from Rancher.
* More than one minor version at once, unless *allow minor skip* is set explicitly (unsafe).

## Notifications

Upgrades and batches emit events — pending approval, started, completed, degraded, failed,
rolled back, wave paused — see [operations.md](operations.md#notifications).
