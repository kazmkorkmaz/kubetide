import type { Distro } from './types'

export interface DistroMeta {
  id: Distro
  label: string
  short: string
  /** categorical identity color (validated dark palette, fixed order: k3s, rke2, k0s, k8s) */
  color: string
  vendor: string
  upgradeSupported: boolean
  versionExample: string
  registriesPath?: string
  configMapName?: string
}

export const DISTROS: Record<Distro, DistroMeta> = {
  k3s: {
    id: 'k3s', label: 'k3s', short: 'K3', color: '#338ced', vendor: 'SUSE / Rancher',
    upgradeSupported: true, versionExample: 'v1.33.5+k3s1',
    registriesPath: '/etc/rancher/k3s/registries.yaml', configMapName: 'k3s-registries',
  },
  rke2: {
    id: 'rke2', label: 'RKE2', short: 'R2', color: '#e76624', vendor: 'SUSE / Rancher',
    upgradeSupported: true, versionExample: 'v1.33.5+rke2r1',
    registriesPath: '/etc/rancher/rke2/registries.yaml', configMapName: 'rke2-registries',
  },
  k0s: {
    id: 'k0s', label: 'k0s', short: 'K0', color: '#00a888', vendor: 'Mirantis',
    upgradeSupported: false, versionExample: 'v1.33.5+k0s.0',
  },
  k8s: {
    id: 'k8s', label: 'Kubernetes', short: 'K8', color: '#d28e05', vendor: 'Upstream (kubeadm)',
    upgradeSupported: false, versionExample: 'v1.33.5',
  },
  unknown: {
    id: 'unknown', label: 'Unknown', short: '??', color: '#64748b', vendor: '—',
    upgradeSupported: false, versionExample: 'v1.33.5',
  },
}

export const DISTRO_ORDER: Distro[] = ['k3s', 'rke2', 'k0s', 'k8s']

export function distroMeta(d?: string): DistroMeta {
  return DISTROS[(d as Distro) ?? 'unknown'] ?? DISTROS.unknown
}

/** "v1.30.4+k3s1" → "v1.30.4" */
export function shortVersion(v?: string) {
  return v ? v.split('+')[0] : '—'
}

export const METHODS: Record<string, { label: string; desc: string; maxHop: number }> = {
  suc: { label: 'system-upgrade-controller', desc: 'SUC Plans replace the k3s/RKE2 binary on each node', maxHop: 1 },
  kubeadm: { label: 'kubeadm', desc: 'Per-node pod runs kubeadm upgrade, then swaps kubelet and restarts it', maxHop: 1 },
  k0s: { label: 'k0s binary swap', desc: 'Per-node pod installs the new k0s binary and restarts the k0s service', maxHop: 1 },
}

export function methodMeta(m?: string) {
  return METHODS[m ?? ''] ?? { label: m || '—', desc: '', maxHop: 99 }
}
