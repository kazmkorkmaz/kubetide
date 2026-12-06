import type { UpgradeOptions } from '../api/types'

export type Method = 'suc' | 'kubeadm' | 'k0s'
export type FieldType = 'number' | 'bool' | 'string' | 'tolerations' | 'map'

export interface FieldDef {
  path: string // dot path into UpgradeOptions
  label: string
  type: FieldType
  help: string // what it does, in one or two sentences
  why?: string // when you would change it
  maps?: string // where it ends up (SUC Plan field, kubectl flag, …)
  methods: Method[]
  min?: number
  max?: number
  unit?: string
  placeholder?: string
  danger?: boolean
  dependsOn?: string // only relevant when this boolean path is true
}

export interface SectionDef {
  id: string
  title: string
  desc: string
  fields: FieldDef[]
}

const ALL: Method[] = ['suc', 'kubeadm', 'k0s']
const SUC: Method[] = ['suc']
const NODE: Method[] = ['kubeadm', 'k0s']

export const SECTIONS: SectionDef[] = [
  {
    id: 'rollout',
    title: 'Rollout',
    desc: 'How many nodes move at once and how long each phase may take.',
    fields: [
      {
        path: 'server_concurrency', label: 'Control-plane concurrency', type: 'number', methods: SUC, min: 1, max: 10, unit: 'nodes',
        help: 'How many control-plane (server) nodes system-upgrade-controller upgrades at the same time.',
        why: 'Keep at 1 on clusters with embedded etcd: upgrading two of three etcd members at once loses quorum.',
        maps: 'Plan (server) · spec.concurrency',
      },
      {
        path: 'agent_concurrency', label: 'Worker concurrency', type: 'number', methods: ALL, min: 1, max: 50, unit: 'nodes',
        help: 'How many worker nodes are upgraded in parallel once the control plane is done.',
        why: 'Higher is faster but removes more capacity at once. Make sure the remaining nodes can absorb the drained pods.',
        maps: 'Plan (agent) · spec.concurrency  /  kubeadm·k0s: batch size',
      },
      {
        path: 'server_timeout_minutes', label: 'Control-plane timeout', type: 'number', methods: ALL, min: 5, max: 600, unit: 'min',
        help: 'SUC: the whole control-plane phase must finish within this time. kubeadm/k0s: limit per control-plane node.',
        why: 'Raise it for slow image pulls or large etcd databases. When it expires the job fails, nodes are left as they are.',
        maps: 'Kubetide engine',
      },
      {
        path: 'agent_timeout_minutes', label: 'Worker timeout', type: 'number', methods: ALL, min: 5, max: 1440, unit: 'min',
        help: 'SUC: the whole worker phase must finish within this time. kubeadm/k0s: limit per worker node.',
        why: 'Scale it with the number of workers ÷ concurrency and how long drains take.',
        maps: 'Kubetide engine',
      },
      {
        path: 'allow_minor_skip', label: 'Allow skipping minor versions', type: 'bool', methods: SUC, danger: true,
        help: 'Lets one job jump more than one minor version (e.g. 1.30 → 1.33). Kubernetes only supports upgrading the control plane one minor at a time.',
        why: 'Leave off. Skipping minors can break API migrations, etcd storage versions and add-ons. Use the Upgrade path tab to step through each minor instead.',
        maps: 'Kubetide validation',
      },
    ],
  },
  {
    id: 'prep',
    title: 'Node preparation',
    desc: 'What happens to a node before it is upgraded.',
    fields: [
      {
        path: 'cordon', label: 'Cordon nodes', type: 'bool', methods: ALL,
        help: 'Marks the node unschedulable while it is upgraded so no new pods land on it. It is uncordoned again when the node is back on the new version.',
        why: 'Turning it off only makes sense for throwaway clusters.',
        maps: 'Plan · spec.cordon  /  kubectl cordon',
      },
      {
        path: 'drain_servers', label: 'Drain control-plane nodes', type: 'bool', methods: ALL,
        help: 'Evicts regular workloads from control-plane nodes before upgrading them.',
        why: 'Enable if you run application pods on your servers (common on small k3s clusters). Static control-plane pods and DaemonSets are never evicted.',
        maps: 'Plan (server) · spec.drain',
      },
      {
        path: 'drain_agents', label: 'Drain worker nodes', type: 'bool', methods: ALL,
        help: 'Evicts workloads from each worker before upgrading it, so they restart elsewhere instead of being killed by the restart.',
        why: 'Keep on for production. Single-node clusters are never drained (there is nowhere to move pods).',
        maps: 'Plan (agent) · spec.drain',
      },
    ],
  },
  {
    id: 'drain',
    title: 'Drain behaviour',
    desc: 'Applies whenever a node is drained (see Node preparation).',
    fields: [
      {
        path: 'drain.ignore_daemonsets', label: 'Ignore DaemonSets', type: 'bool', methods: ALL,
        help: 'Skips DaemonSet pods during the drain. They would be recreated on the same node immediately anyway.',
        why: 'Almost always on — without it the drain refuses to start on any node that runs a DaemonSet.',
        maps: 'spec.drain.ignoreDaemonSets  /  --ignore-daemonsets',
      },
      {
        path: 'drain.delete_emptydir_data', label: 'Delete emptyDir data', type: 'bool', methods: ALL,
        help: 'Allows evicting pods that use emptyDir volumes. The data in those volumes is lost when the pod moves.',
        why: 'emptyDir is scratch space by design, so this is usually safe. Turn off if a workload keeps state it cannot rebuild — the drain then stops at that pod.',
        maps: 'spec.drain.deleteEmptydirData  /  --delete-emptydir-data',
      },
      {
        path: 'drain.force', label: 'Force', type: 'bool', methods: ALL, danger: true,
        help: 'SUC: also deletes bare pods that no controller would recreate. kubeadm/k0s: keep going with the upgrade even if some pods could not be drained in time.',
        why: 'Only enable if you know which pods are unmanaged and accept losing them.',
        maps: 'spec.drain.force  /  --force',
      },
      {
        path: 'drain.disable_eviction', label: 'Delete instead of evict', type: 'bool', methods: ALL, danger: true,
        help: 'Deletes pods directly instead of using the Eviction API. This bypasses PodDisruptionBudgets.',
        why: 'Use only when a PDB is misconfigured and blocks every drain. Your workloads lose their availability guarantee during the upgrade.',
        maps: 'spec.drain.disableEviction  /  --disable-eviction',
      },
      {
        path: 'drain.timeout_seconds', label: 'Drain timeout', type: 'number', methods: ALL, min: 0, max: 86400, unit: 's',
        help: 'Maximum time to wait for a node to drain. 0 waits forever.',
        why: 'Without a limit a PodDisruptionBudget that never allows an eviction stalls the whole upgrade.',
        maps: 'spec.drain.timeout (ns)  /  --timeout',
      },
      {
        path: 'drain.grace_period_seconds', label: 'Pod grace period', type: 'number', methods: ALL, min: -1, max: 3600, unit: 's',
        help: 'How long evicted pods get to shut down. -1 uses each pod\'s own terminationGracePeriodSeconds.',
        why: 'Lower it to speed up drains of slow-stopping pods; raise it for databases that need time to flush.',
        maps: 'spec.drain.gracePeriod  /  --grace-period',
      },
      {
        path: 'drain.skip_wait_for_delete_timeout', label: 'Skip wait for deleted pods', type: 'number', methods: SUC, min: 0, max: 3600, unit: 's',
        help: 'Pods whose deletion started longer ago than this are not waited for (e.g. stuck on a dead node).',
        why: 'Prevents a drain from hanging on pods that are already terminating forever.',
        maps: 'spec.drain.skipWaitForDeleteTimeout',
      },
      {
        path: 'drain.pod_selector', label: 'Only drain pods matching', type: 'string', methods: ALL, placeholder: 'app=web,tier=frontend',
        help: 'Label selector (key=value, comma separated). When set, only matching pods are drained; everything else stays and restarts with the node.',
        why: 'Leave empty to drain everything. Useful when only a few workloads need graceful handling.',
        maps: 'spec.drain.podSelector  /  --pod-selector',
      },
    ],
  },
  {
    id: 'scheduling',
    title: 'Scheduling',
    desc: 'Where system-upgrade-controller may run its upgrade jobs.',
    fields: [
      {
        path: 'server_tolerations', label: 'Control-plane tolerations', type: 'tolerations', methods: SUC,
        help: 'Taints the server upgrade job tolerates. The upgrade pod must run on every control-plane node, so it has to tolerate their taints.',
        why: 'Add your own taints here if you taint servers (e.g. dedicated=infra:NoSchedule). RKE2 etcd-only nodes need node-role.kubernetes.io/etcd:NoExecute.',
        maps: 'Plan (server) · spec.tolerations',
      },
      {
        path: 'agent_tolerations', label: 'Worker tolerations', type: 'tolerations', methods: SUC,
        help: 'Taints the worker upgrade job tolerates.',
        why: 'Workers with taints (GPU, spot, dedicated pools) are skipped silently unless their taints are listed here.',
        maps: 'Plan (agent) · spec.tolerations',
      },
      {
        path: 'agent_node_selector', label: 'Worker node selector', type: 'map', methods: SUC,
        help: 'Extra labels a worker must have to be upgraded by this job. Workers without them stay on the current version.',
        why: 'Upgrade one node pool at a time, e.g. pool=blue.',
        maps: 'Plan (agent) · spec.nodeSelector.matchLabels',
      },
    ],
  },
  {
    id: 'health',
    title: 'Health validation',
    desc: 'Compare nodes and workloads before and after the upgrade, so an upgrade only succeeds when it broke nothing.',
    fields: [
      {
        path: 'health_check', label: 'Validate health after upgrade', type: 'bool', methods: ALL,
        help: 'Kubetide snapshots nodes, Deployments, StatefulSets, DaemonSets and failing pods before the upgrade. Afterwards it waits until everything that was healthy before is healthy again.',
        why: 'Things that were already broken before the upgrade are listed but ignored. Turn this off only for throwaway clusters.',
        maps: 'Kubetide engine',
      },
      {
        path: 'health_timeout_minutes', label: 'Recovery timeout', type: 'number', methods: ALL, min: 1, max: 120, unit: 'min',
        dependsOn: 'health_check',
        help: 'How long workloads may take to become ready again after the last node was upgraded.',
        why: 'Raise it for slow-starting stateful apps (databases, search clusters) that need minutes to rejoin.',
        maps: 'Kubetide engine',
      },
      {
        path: 'health_fail_on_regression', label: 'Fail the upgrade on regressions', type: 'bool', methods: ALL,
        dependsOn: 'health_check',
        help: 'When something is still broken at the timeout, mark the job failed (a batch then stops). Off: the job completes as "degraded" with a warning.',
        why: 'Keep on for production waves so a broken cluster stops the rollout before it reaches the next wave.',
        maps: 'Kubetide engine · batch stop-on-failure',
      },
    ],
  },
  {
    id: 'images',
    title: 'Images & controller',
    desc: 'Images and sources, e.g. for air-gapped or mirrored registries.',
    fields: [
      {
        path: 'upgrade_image', label: 'Upgrade image', type: 'string', methods: SUC, placeholder: 'rancher/k3s-upgrade (auto)',
        help: 'Image repository SUC runs on each node; the tag is the target version. Empty picks rancher/k3s-upgrade or rancher/rke2-upgrade automatically.',
        why: 'Point it at your private registry mirror in air-gapped environments, e.g. registry.local/rancher/k3s-upgrade.',
        maps: 'Plan · spec.upgrade.image',
      },
      {
        path: 'service_account_name', label: 'Service account', type: 'string', methods: SUC, placeholder: 'system-upgrade',
        help: 'Service account the upgrade jobs run as. It needs permission to cordon and drain nodes.',
        why: 'Change only if you installed system-upgrade-controller with a custom service account.',
        maps: 'Plan · spec.serviceAccountName',
      },
      {
        path: 'suc_version', label: 'Controller version', type: 'string', methods: SUC, placeholder: 'v0.13.4',
        help: 'system-upgrade-controller release Kubetide installs if the cluster does not have it yet. An existing installation is left untouched.',
        why: 'Pin a version your organisation has validated.',
        maps: 'Kubetide installer',
      },
      {
        path: 'suc_manifest_base_url', label: 'Controller manifest source', type: 'string', methods: SUC,
        placeholder: 'https://github.com/rancher/system-upgrade-controller/releases/download',
        help: 'Base URL Kubetide downloads crd.yaml and system-upgrade-controller.yaml from (<base>/<version>/…).',
        why: 'Serve the manifests from an internal mirror when the Kubetide server cannot reach GitHub.',
        maps: 'Kubetide installer',
      },
      {
        path: 'node_image', label: 'Node upgrade image', type: 'string', methods: NODE, placeholder: 'busybox:1.36',
        help: 'Image of the privileged pod Kubetide runs on each node. It only needs sh and nsenter — the actual work runs in the host namespace.',
        why: 'Use a mirrored busybox (or any image with sh + nsenter) when Docker Hub is not reachable.',
        maps: 'Pod · spec.containers[0].image',
      },
    ],
  },
]

export const ALL_FIELDS = SECTIONS.flatMap(s => s.fields)

export function getPath(o: unknown, path: string): unknown {
  return path.split('.').reduce<any>((acc, k) => (acc == null ? undefined : acc[k]), o)
}

export function setPath<T>(o: T, path: string, value: unknown): T {
  const keys = path.split('.')
  const clone: any = Array.isArray(o) ? [...(o as any)] : { ...(o as any) }
  let cur = clone
  keys.slice(0, -1).forEach(k => {
    cur[k] = { ...(cur[k] ?? {}) }
    cur = cur[k]
  })
  cur[keys[keys.length - 1]] = value
  return clone
}

export function fieldsFor(method: Method) {
  return SECTIONS.map(s => ({ ...s, fields: s.fields.filter(f => f.methods.includes(method)) })).filter(s => s.fields.length)
}

export function isChanged(a: unknown, b: unknown) {
  return JSON.stringify(a ?? null) !== JSON.stringify(b ?? null)
}

export function changedPaths(value: UpgradeOptions, defaults: UpgradeOptions, method: Method) {
  return ALL_FIELDS.filter(f => f.methods.includes(method) && isChanged(getPath(value, f.path), getPath(defaults, f.path))).map(f => f.path)
}

/** Client-side mirror of the backend validation, for instant feedback. */
export function validate(o: UpgradeOptions, method: Method): Record<string, string> {
  const errs: Record<string, string> = {}
  for (const f of ALL_FIELDS) {
    if (!f.methods.includes(method)) continue
    const v = getPath(o, f.path)
    if (f.type === 'number') {
      if (typeof v !== 'number' || Number.isNaN(v)) errs[f.path] = 'must be a number'
      else if (f.min !== undefined && v < f.min) errs[f.path] = `minimum ${f.min}`
      else if (f.max !== undefined && v > f.max) errs[f.path] = `maximum ${f.max}`
    }
    if (f.type === 'bool' && typeof v !== 'boolean') errs[f.path] = 'must be true or false'
    if (f.type === 'string' && v != null && typeof v !== 'string') errs[f.path] = 'must be text'
    if (f.type === 'string' && typeof v === 'string' && /[\s"'`$;&|]/.test(v) && f.path !== 'drain.pod_selector') errs[f.path] = 'contains invalid characters'
    if (f.type === 'tolerations') {
      if (!Array.isArray(v)) errs[f.path] = 'must be a list'
      else (v as any[]).forEach((t, i) => {
        if (t.operator && !['Exists', 'Equal'].includes(t.operator)) errs[f.path] = `#${i + 1}: operator must be Exists or Equal`
        if (t.operator === 'Exists' && t.value) errs[f.path] = `#${i + 1}: Exists cannot have a value`
        if (t.effect && !['NoSchedule', 'PreferNoSchedule', 'NoExecute'].includes(t.effect)) errs[f.path] = `#${i + 1}: unknown effect`
      })
    }
    if (f.type === 'map' && (v == null || typeof v !== 'object' || Array.isArray(v))) errs[f.path] = 'must be a key: value map'
  }
  return errs
}
