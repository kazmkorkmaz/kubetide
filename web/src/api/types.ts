export type Distro = 'rke2' | 'k3s' | 'k8s' | 'k0s' | 'unknown'
export type UpgradeMethod = 'suc' | 'kubeadm' | 'k0s'

export interface RancherInfo {
  managed: boolean
  agent_version?: string
  server_url?: string
  cluster_id?: string
  provisioned: boolean
  mode?: 'provisioned' | 'imported' | 'local'
  agent_ready: boolean
}

export interface NodeProgress {
  name: string
  role: 'control-plane' | 'worker'
  from: string
  to: string
  current: string
  phase: 'pending' | 'draining' | 'upgrading' | 'verifying' | 'done' | 'failed' | 'skipped'
  message?: string
  started_at?: string
  finished_at?: string
}

/** Expensive inventory tier (needs listing pods), refreshed every few minutes. */
export interface ClusterStats {
  pod_count: number
  pods: PodPhaseCounts
  resources: ResourceTotals
  metrics_available: boolean
  namespace_count: number
  problem_pods: PodProblem[]
  events: EventSummary[]
}

export interface AgentSession {
  cluster_id: string
  replica_id: string
  agent_version: string
  remote_addr: string
  connected_at: string
  last_seen: string
}

export interface Cluster {
  id: string
  name: string
  /** dev, staging, prod — orders rollouts; empty = guessed from the name */
  environment?: string
  /** '' follows the global proxy setting · custom · direct (no proxy) */
  proxy_mode?: ProxyMode
  proxy_url?: string
  proxy_username?: string
  no_proxy?: string
  /** direct: Kubetide connects to the API server · agent: an in-cluster agent connects out */
  mode: 'direct' | 'agent'
  api_endpoint: string
  ca_cert: string
  distro: Distro
  status: 'connected' | 'disconnected' | 'error'
  status_message?: string
  current_version: string
  node_count: number
  ready_count: number
  pod_count: number
  latest_stable: string
  latest_version: string
  versions_behind: number
  upgrade_supported: boolean
  upgrade_method: UpgradeMethod | ''
  rancher?: RancherInfo
  /** when the shown state was read from the cluster (background inventory) */
  observed_at?: string
  /** the shown state is the last one read successfully; the latest read failed or is old */
  stale: boolean
  last_error?: string
  failures?: number
  not_ready_nodes: string[]
  stats?: ClusterStats
  stats_at?: string
  agent?: AgentSession
  created_at: string
  updated_at: string
}

export interface AgentSetup {
  cluster: Cluster
  server_url: string
  /** contains the agent token — shown once */
  manifest: string
}

export interface SystemInfo {
  replica_id: string
  replicas: { id: string; addr: string; started_at: string; last_seen: string }[]
  database: 'sqlite' | 'postgres'
  shared_cache: boolean
  sharded: boolean
  inventory: { interval_seconds: number; stats_interval_seconds: number; workers: number; max_backoff_seconds: number }
  max_concurrent_upgrades: number
}

export interface NodeInfo {
  name: string
  roles: string[]
  status: 'Ready' | 'NotReady' | 'Unknown'
  version: string
  internal_ip: string
  labels: Record<string, string>
  memory_pressure: boolean
  disk_pressure: boolean
  pid_pressure: boolean
  pod_count: number
  os_image: string
  kernel_version: string
  container_runtime: string
  architecture: string
  unschedulable: boolean
  taints: string[]
  created_at: string
  /** millicores */
  cpu_capacity: number
  cpu_allocatable: number
  cpu_requests: number
  /** -1 when metrics-server is unavailable */
  cpu_usage: number
  /** bytes */
  memory_capacity: number
  memory_allocatable: number
  memory_requests: number
  memory_usage: number
  pod_capacity: number
}

export interface ResourceTotals {
  cpu_capacity: number
  cpu_allocatable: number
  cpu_requests: number
  cpu_usage: number
  memory_capacity: number
  memory_allocatable: number
  memory_requests: number
  memory_usage: number
  pod_capacity: number
}

export interface PodPhaseCounts {
  running: number
  pending: number
  succeeded: number
  failed: number
  unknown: number
}

export interface WorkloadCounts {
  deployments: number
  deployments_ready: number
  statefulsets: number
  statefulsets_ready: number
  daemonsets: number
  daemonsets_ready: number
  services: number
}

export interface NamespaceSummary {
  name: string
  status: string
  pod_count: number
  cpu_requests: number
  memory_requests: number
}

export interface EventSummary {
  type: string
  reason: string
  kind: string
  object: string
  namespace: string
  message: string
  count: number
  last_seen: string
}

export interface PodProblem {
  namespace: string
  name: string
  phase: string
  reason: string
  restarts: number
  node: string
}

export interface ClusterInfo {
  observed_at?: string
  nodes: NodeInfo[]
  current_version: string
  distro: Distro
  latest_stable: string
  versions_behind: number
  server_count: number
  agent_count: number
  ready_count: number
  pod_count: number
  namespace_count: number
  created_at: string
  version_skew: boolean
  pods: PodPhaseCounts
  resources: ResourceTotals
  metrics_available: boolean
  rancher?: RancherInfo
  workloads?: WorkloadCounts
  namespaces?: NamespaceSummary[]
  events?: EventSummary[]
  problem_pods?: PodProblem[]
}

export interface VersionInfo {
  distro: Distro
  source: 'github' | 'fallback'
  stable: string
  latest: string
  fetched_at: string
}

export interface PreflightCheck {
  name: string
  status: 'pass' | 'fail' | 'warn'
  message: string
}

export interface PreflightResults {
  checks: PreflightCheck[]
  passed: boolean
  summary: string
}

export interface UpgradeJob {
  id: string
  cluster_id: string
  cluster: Cluster
  strategy: 'rolling' | 'canary'
  distro?: Distro
  method?: UpgradeMethod | ''
  node_progress?: string
  options?: string // JSON UpgradeOptions
  current_version: string
  target_version: string
  status:
    | 'pending_approval'
    | 'approved'
    | 'rejected'
    | 'in_progress'
    | 'completed'
    | 'failed'
    | 'rolling_back'
    | 'rolled_back'
  preflight_status: 'pass' | 'fail' | 'skipped'
  preflight_results: string
  created_by: string
  approved_by: string
  approval_comment: string
  error_message: string
  health_status?: '' | 'checking' | 'healthy' | 'degraded' | 'skipped'
  health_report?: string // JSON HealthReport
  batch_id?: string
  created_at: string
  updated_at: string
  approved_at?: string
  started_at?: string
  completed_at?: string
}

export interface LogEntry {
  job_id: string
  level: 'info' | 'warn' | 'error'
  source: string
  message: string
  timestamp: string
}

export interface UpgradeLog {
  id: number
  upgrade_job_id: string
  level: 'info' | 'warn' | 'error'
  source: string
  message: string
  created_at: string
}

export interface Registry {
  id: string
  name: string
  url: string
  username: string
  insecure: boolean
  created_at: string
}

export interface ImageCheck {
  image: string
  exists: boolean
  error?: string
}

export interface RegistryCheckResult {
  registry: string
  total_images: number
  present: number
  missing: number
  errors: number
  images: ImageCheck[]
}

export interface PlanStep {
  from: string
  to: string
  from_minor: number
  to_minor: number
  risk: 'low' | 'medium' | 'high'
  notes: string[]
}

export interface RancherUpgrade {
  required_version: string
  reason: string
  before_step: number
}

export interface UpgradePlan {
  from: string
  to: string
  steps: PlanStep[]
  total_steps: number
  warnings: string[]
  rancher_upgrades?: RancherUpgrade[]
  feasible: boolean
}

export interface DownloadURL {
  label: string
  url: string
}

export interface BundleResult {
  type: string
  content: string
  content_type: string
  filename: string
  image_count: number
  download_urls: DownloadURL[]
}

export interface InstalledTool {
  name: string
  release_name: string
  app_version: string
  chart_version: string
  namespace: string
  method: 'helm' | 'manifest' | 'operator'
  category: string
  status: string
}

export type CompatStatus = 'ok' | 'warn' | 'unknown' | 'break'

export interface CompatResult {
  tool: string
  version: string
  k8s_min: number
  k8s_max: number
  status: CompatStatus
  note: string
}

export interface WorkloadResponse {
  tools: InstalledTool[]
  compat_current?: CompatResult[]
  compat_target?: CompatResult[]
}

export interface RegistryMirror {
  source: string
  endpoints: string[]
}

export interface Toleration {
  key?: string
  operator?: 'Exists' | 'Equal' | ''
  value?: string
  effect?: 'NoSchedule' | 'PreferNoSchedule' | 'NoExecute' | ''
}

export interface DrainOptions {
  ignore_daemonsets: boolean
  delete_emptydir_data: boolean
  force: boolean
  disable_eviction: boolean
  timeout_seconds: number
  grace_period_seconds: number
  skip_wait_for_delete_timeout: number
  pod_selector: string
}

export interface UpgradeOptions {
  server_concurrency: number
  agent_concurrency: number
  allow_minor_skip: boolean
  server_timeout_minutes: number
  agent_timeout_minutes: number
  cordon: boolean
  drain_servers: boolean
  drain_agents: boolean
  drain: DrainOptions
  server_tolerations: Toleration[]
  agent_tolerations: Toleration[]
  agent_node_selector: Record<string, string>
  upgrade_image: string
  service_account_name: string
  suc_version: string
  suc_manifest_base_url: string
  node_image: string
  health_check: boolean
  health_timeout_minutes: number
  health_fail_on_regression: boolean
}

export interface HealthIssue {
  kind: 'node' | 'workload' | 'pod'
  object: string
  message: string
}

export interface HealthReport {
  status: 'checking' | 'healthy' | 'degraded' | 'skipped'
  message: string
  before_at: string
  checked_at: string
  nodes: number
  nodes_ready: number
  workloads_checked: number
  workloads_healthy: number
  issues: HealthIssue[]
  pre_existing: HealthIssue[]
}

export type BatchStatus = 'pending_approval' | 'rejected' | 'running' | 'paused' | 'completed' | 'failed' | 'cancelled'
export type BatchItemStatus = 'waiting' | 'running' | 'completed' | 'degraded' | 'failed' | 'skipped'

export interface BatchItem {
  id: string
  batch_id: string
  cluster_id: string
  cluster?: Cluster
  wave: number
  position: number
  current_version: string
  target_version: string
  job_id: string
  status: BatchItemStatus
  message: string
  updated_at: string
  job?: UpgradeJob
}

export interface UpgradeBatch {
  id: string
  name: string
  status: BatchStatus
  strategy: 'rolling' | 'canary'
  options: string
  stop_on_failure: boolean
  wave_approval: 'auto' | 'manual'
  max_parallel: number
  current_wave: number
  created_by: string
  approved_by: string
  approval_comment: string
  error_message: string
  items: BatchItem[]
  waves: number[]
  created_at: string
  updated_at: string
  approved_at?: string
  started_at?: string
  completed_at?: string
}

export interface ClusterSuggestion {
  cluster_id: string
  name: string
  distro: Distro
  connected: boolean
  current_version: string
  supported: boolean
  reason?: string
  busy: boolean
  candidates: string[]
  suggested: string
  versions_error?: string
  observed_at: string
}

// ── auth ──
export interface AuthProviders {
  local?: { enabled: boolean; label?: string }
  ldap?: { enabled: boolean; label?: string }
  oidc?: { enabled: boolean; label?: string }
}

// ── cluster settings ──
export type ProxyMode = '' | 'custom' | 'direct'
export interface ClusterSettings {
  environment?: string
  proxy_mode?: ProxyMode
  proxy_url?: string
  proxy_username?: string
  /** write-only; empty keeps the stored password */
  proxy_password?: string
  no_proxy?: string
}

// ── settings ──
export interface AppSettings {
  proxy: { enabled: boolean; url: string; username: string; password: string; no_proxy: string }
  releases: {
    mode: 'scheduled' | 'manual' | 'offline'
    interval: string
    api_base: string
    token?: string
    manual_versions: Record<string, string[]>
  }
  audit: { retention_days: number }
}

export interface ReleaseDistro {
  source: string
  count: number
  latest: string
  stable: string
  fetched_at: string
  error?: string
  error_at?: string
}
export interface ReleaseSummary {
  mode: string
  interval: string
  last_check: string
  next_check?: string
  checked_by: string
  distros: Record<string, ReleaseDistro>
}

// ── audit ──
export interface AuditEvent {
  id: number
  time: string
  user: string
  role: string
  source: string
  action: string
  target_type: string
  target_id: string
  method: string
  path: string
  status: number
  success: boolean
  ip: string
  detail: string
}

// ── notifications ──
export type ChannelType = 'slack' | 'teams' | 'email' | 'webhook'
export type Severity = 'info' | 'warning' | 'critical'
export interface NotificationChannel {
  id: string
  name: string
  type: ChannelType
  config: Record<string, any>
  events: string[]
  min_severity: Severity
  enabled: boolean
  last_sent?: string | null
  last_error?: string
  created_at?: string
  updated_at?: string
}

// ── intelligence ──
export type Readiness = 'ready' | 'caution' | 'blocked' | 'up_to_date' | 'unsupported' | 'unknown'
export interface IntelFinding { severity: Severity; code: string; title: string; detail?: string; fix?: string }
export interface WorkloadRisk { kind: string; severity: Severity; namespace: string; name: string; object: string; detail: string }
export interface StopPlan {
  strategy: 'rolling' | 'canary'
  stop_on_failure: boolean
  health_check: boolean
  fail_on_regression: boolean
  before_upgrade: string[]
  on_failure: string[]
  recovery: string[]
}
export interface IntelAssessment {
  cluster_id: string
  name: string
  distro: string
  environment: string
  environment_guessed: boolean
  current_version: string
  nodes: number
  readiness: Readiness
  findings: IntelFinding[]
  recommended_target?: string
  target_reason?: string
  candidates: string[]
  latest_stable: string
  minors_behind: number
  hops_to_latest: number
  patch_available: boolean
  supported: boolean
  urgency: number
  urgency_reasons: string[]
  workload_risks: WorkloadRisk[]
  risk_counts: Record<string, number>
  stop_plan: StopPlan
  observed_at?: string
  stats_at?: string
}
export interface IntelWave { number: number; label: string; clusters: string[]; reason: string }
export interface IntelReport {
  generated_at: string
  summary: {
    total: number; ready: number; caution: number; blocked: number; up_to_date: number
    unsupported: number; unknown: number; critical: number; out_of_support: number
  }
  clusters: IntelAssessment[]
  rollout: IntelWave[]
  excluded: string[]
  releases_note: string
}
