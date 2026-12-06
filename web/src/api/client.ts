import axios from 'axios'
import type {
  Cluster,
  ClusterInfo,
  PreflightResults,
  UpgradeJob,
  UpgradeLog,
  VersionInfo,
  Registry,
  RegistryCheckResult,
  UpgradePlan,
  BundleResult, UpgradeOptions } from './types'

const http = axios.create({ baseURL: '/api' })

http.interceptors.request.use((config) => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  return config
})

http.interceptors.response.use(
  (r) => r,
  (err) => {
    if (err.response?.status === 401) {
      localStorage.removeItem('token')
      window.location.href = '/login'
    }
    return Promise.reject(err)
  }
)

const unwrap = <T>(res: { data: { data: T } }) => res.data.data

// Auth
export const login = (username: string, password: string, provider?: 'local' | 'ldap') =>
  http.post<{ data: { token: string; user: import('../stores/auth').SessionUser } }>('/auth/login', { username, password, provider }).then(unwrap)

export const getMe = () =>
  http.get<{ data: import('../stores/auth').SessionUser }>('/auth/me').then(unwrap)

export const getAuthProviders = () =>
  http.get<{ data: import('./types').AuthProviders }>('/auth/providers').then(unwrap)

/** Full-page redirect to the identity provider; it comes back to /login#token=… */
export const oidcLoginURL = (redirect = '/') => `/api/auth/oidc/login?redirect=${encodeURIComponent(redirect)}`

// Settings (admin)
export const getSettings = () => http.get<{ data: import('./types').AppSettings }>('/settings').then(unwrap)
export const putSettings = (s: import('./types').AppSettings) =>
  http.put<{ data: import('./types').AppSettings }>('/settings', s).then(unwrap)
export const getReleaseStatus = () =>
  http.get<{ data: import('./types').ReleaseSummary }>('/settings/releases').then(unwrap)
export const checkReleases = () =>
  http.post<{ data: import('./types').ReleaseSummary }>('/settings/releases/check').then(unwrap)

// Audit (admin)
export const getAudit = (q: Record<string, string | number | boolean | undefined>) =>
  http.get<{ data: import('./types').AuditEvent[] }>('/audit', { params: q }).then(unwrap)
export const auditCSV = (q: Record<string, string | number | boolean | undefined>) =>
  http.get('/audit', { params: { ...q, format: 'csv' }, responseType: 'blob' }).then((r) => r.data as Blob)

// Notifications (admin)
export const getNotificationEvents = () =>
  http.get<{ data: { type: string; description: string }[] }>('/notifications/events').then(unwrap)
export const getChannels = () =>
  http.get<{ data: import('./types').NotificationChannel[] }>('/notifications/channels').then(unwrap)
export const saveChannel = (c: Partial<import('./types').NotificationChannel>) =>
  (c.id
    ? http.put<{ data: import('./types').NotificationChannel }>(`/notifications/channels/${c.id}`, c)
    : http.post<{ data: import('./types').NotificationChannel }>('/notifications/channels', c)
  ).then(unwrap)
export const deleteChannel = (id: string) => http.delete(`/notifications/channels/${id}`)
export const testChannel = (id: string) =>
  http.post<{ data: { message: string } }>(`/notifications/channels/${id}/test`).then(unwrap)

// Upgrade intelligence
export const getIntelligence = () =>
  http.get<{ data: import('./types').IntelReport }>('/intelligence').then(unwrap)
export const getClusterIntelligence = (id: string) =>
  http.get<{ data: import('./types').IntelAssessment }>(`/clusters/${id}/intelligence`).then(unwrap)

// Clusters
export const getClusters = () =>
  http.get<{ data: Cluster[] }>('/clusters').then(unwrap)

/** Every cluster read live from its API server (not the background inventory). */
export const getClustersLive = () =>
  http.get<{ data: Cluster[] }>('/clusters', { params: { refresh: 'true' } }).then(unwrap)

export const getCluster = (id: string) =>
  http.get<{ data: Cluster }>(`/clusters/${id}`).then(unwrap)

/** One cluster read live — use before showing anything an operator will act on. */
export const getClusterLive = (id: string) =>
  http.get<{ data: Cluster }>(`/clusters/${id}`, { params: { refresh: 'true' } }).then(unwrap)

export const createCluster = (data: {
  name: string
  api_endpoint: string
  ca_cert?: string
  token: string
}) => http.post<{ data: Cluster }>('/clusters', data).then(unwrap)

export const updateCluster = (id: string, data: { name?: string; api_endpoint?: string; ca_cert?: string; token?: string } & import('./types').ClusterSettings) =>
  http.put<{ data: Cluster }>(`/clusters/${id}`, data).then(unwrap)

/** Registers a cluster reached through an in-cluster agent; returns the manifest to apply. */
export const createAgentCluster = (data: { name: string; server_url?: string }) =>
  http.post<{ data: import('./types').AgentSetup }>('/clusters', { ...data, mode: 'agent' }).then(unwrap)

/** New agent token (the old one stops working) and the manifest that carries it. */
export const rotateAgentToken = (id: string, server_url?: string) =>
  http.post<{ data: import('./types').AgentSetup }>(`/clusters/${id}/agent/token`, { server_url }).then(unwrap)

export const getSystemInfo = () =>
  http.get<{ data: import('./types').SystemInfo }>('/system').then(unwrap)

export const deleteCluster = (id: string) =>
  http.delete(`/clusters/${id}`)

export const getClusterInfo = (id: string, refresh = false) =>
  http.get<{ data: ClusterInfo }>(`/clusters/${id}/info`, { params: refresh ? { refresh: 'true' } : {} }).then(unwrap)

export const getClusterWorkloads = (id: string, currentVersion?: string, targetVersion?: string) => {
  const params: Record<string, string> = {}
  if (currentVersion) params.current_version = currentVersion
  if (targetVersion) params.target_version = targetVersion
  return http.get<{ data: import('./types').WorkloadResponse }>(`/clusters/${id}/workloads`, { params }).then(unwrap)
}

export const getClusterMirrors = (id: string) =>
  http.get<{ data: import('./types').RegistryMirror[] }>(`/clusters/${id}/mirrors`).then(unwrap)

export const getClusterVersions = (id: string) =>
  http.get<{ data: string[] }>(`/clusters/${id}/versions`).then(unwrap)

export const runPreflight = (clusterId: string) =>
  http.get<{ data: PreflightResults }>(`/clusters/${clusterId}/preflight`).then(unwrap)

export const getDistroVersions = (distro: string) =>
  http.get<{ data: VersionInfo }>(`/versions/${distro}`).then(unwrap)

export const getAllDistroVersions = () =>
  http.get<{ data: Record<string, VersionInfo> }>('/versions').then(unwrap)

/** RKE2-specific tooling (air-gap bundles, registries) still targets RKE2 releases. */
export const getRKE2Versions = () => getDistroVersions('rke2')

// Upgrades
export const getUpgrades = (clusterID?: string) =>
  http.get<{ data: UpgradeJob[] }>('/upgrades', { params: clusterID ? { cluster_id: clusterID } : {} }).then(unwrap)

export const getUpgrade = (id: string) =>
  http.get<{ data: UpgradeJob }>(`/upgrades/${id}`).then(unwrap)

export const createUpgrade = (data: {
  cluster_id: string
  strategy: string
  target_version: string
  options?: UpgradeOptions
}) => http.post<{ data: UpgradeJob }>('/upgrades', data).then(unwrap)

export const getUpgradeOptionDefaults = (clusterId: string, strategy: string) =>
  http.get<{ data: { distro: string; method: string; options: UpgradeOptions } }>('/upgrades/options', { params: { cluster_id: clusterId, strategy } }).then(unwrap)

export const previewUpgradeManifests = (data: { cluster_id: string; strategy: string; target_version: string; options: UpgradeOptions }) =>
  http.post<{ data: { method: string; yaml: string } }>('/upgrades/options/preview', data).then(unwrap)

export const getUpgradeManifests = (id: string) =>
  http.get<{ data: { method: string; yaml: string; options: UpgradeOptions } }>(`/upgrades/${id}/manifests`).then(unwrap)

export const approveUpgrade = (id: string, action: 'approve' | 'reject', comment?: string) =>
  http.post<{ data: UpgradeJob }>(`/upgrades/${id}/approve`, { action, comment }).then(unwrap)

export const cancelUpgrade = (id: string) =>
  http.post(`/upgrades/${id}/cancel`)

export const rollbackUpgrade = (id: string) =>
  http.post(`/upgrades/${id}/rollback`)

export const getUpgradeLogs = (id: string) =>
  http.get<{ data: UpgradeLog[] }>(`/upgrades/${id}/logs`).then(unwrap)

// Version path planner
export const calculatePlan = (from: string, to: string, rancher = false, rancherVersion = '') =>
  http.get<{ data: UpgradePlan }>('/plan', {
    params: { from, to, rancher: rancher ? 'true' : 'false', rancher_version: rancherVersion },
  }).then(unwrap)

// Offline bundle
export const generateBundle = (version: string, type: string, registry = '', arch = 'amd64') =>
  http.get<{ data: BundleResult }>('/bundle', { params: { version, type, registry, arch } }).then(unwrap)

export const bundleDownloadURL = (version: string, type: string, registry = '', arch = 'amd64') =>
  `/api/bundle?version=${encodeURIComponent(version)}&type=${type}&registry=${encodeURIComponent(registry)}&arch=${arch}&download=true&token=${localStorage.getItem('token') ?? ''}`

// Registries
export const getRegistries = () =>
  http.get<{ data: Registry[] }>('/registries').then(unwrap)

export const createRegistry = (data: { name: string; url: string; username?: string; password?: string; insecure?: boolean }) =>
  http.post<{ data: Registry }>('/registries', data).then(unwrap)

export const deleteRegistry = (id: string) =>
  http.delete(`/registries/${id}`)

export const checkRegistry = (id: string, version: string, arch = 'amd64') =>
  http.get<{ data: RegistryCheckResult }>(`/registries/${id}/check`, { params: { version, arch } }).then(unwrap)

// Batch (multi-cluster) upgrades
export const getBatches = () =>
  http.get<{ data: import('./types').UpgradeBatch[] }>('/batches').then(unwrap)

export const getBatch = (id: string) =>
  http.get<{ data: import('./types').UpgradeBatch }>(`/batches/${id}`).then(unwrap)

export const getBatchSuggestions = () =>
  http.get<{ data: import('./types').ClusterSuggestion[] }>('/batches/suggest').then(unwrap)

export const getBatchSuggestionsLive = () =>
  http.get<{ data: import('./types').ClusterSuggestion[] }>('/batches/suggest', { params: { refresh: 'true' } }).then(unwrap)

export const createBatch = (data: {
  name: string
  strategy: string
  options?: UpgradeOptions
  stop_on_failure: boolean
  wave_approval: 'auto' | 'manual'
  /** clusters upgraded at once within a wave (0 = all) */
  max_parallel: number
  items: { cluster_id: string; wave: number; target_version: string }[]
}) => http.post<{ data: import('./types').UpgradeBatch }>('/batches', data).then(unwrap)

export const approveBatch = (id: string, action: 'approve' | 'reject', comment?: string) =>
  http.post<{ data: import('./types').UpgradeBatch }>(`/batches/${id}/approve`, { action, comment }).then(unwrap)

export const continueBatch = (id: string) =>
  http.post<{ data: import('./types').UpgradeBatch }>(`/batches/${id}/continue`).then(unwrap)

export const cancelBatch = (id: string) =>
  http.post<{ data: import('./types').UpgradeBatch }>(`/batches/${id}/cancel`).then(unwrap)
