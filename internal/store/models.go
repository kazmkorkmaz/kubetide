package store

import "time"

// Distro values
const (
	DistroRKE2    = "rke2"
	DistroK3s     = "k3s"
	DistroK8s     = "k8s" // vanilla kubeadm
	DistroK0s     = "k0s"
	DistroUnknown = "unknown"
)

type Cluster struct {
	ID          string `gorm:"primaryKey" json:"id"`
	Name        string `gorm:"uniqueIndex;not null" json:"name"`
	APIEndpoint string `gorm:"not null" json:"api_endpoint"`
	CACert      string `json:"ca_cert"`
	Token       string `json:"-"`                             // never serialized
	Distro      string `gorm:"default:unknown" json:"distro"` // rke2, k3s, k8s, k0s, unknown
	// Mode is how Kubetide reaches the cluster: "direct" (API endpoint + token) or "agent"
	// (an agent inside the cluster connects out to Kubetide and tunnels API requests).
	Mode           string `gorm:"default:direct" json:"mode"`
	AgentTokenHash string `json:"-"` // sha256 of the agent's token
	// Environment (dev, staging, prod) orders rollouts: lower environments go first.
	// Empty: guessed from the name.
	Environment string `json:"environment"`
	// Proxy for reaching the API server: "" = the global proxy setting, "custom" = the
	// fields below, "direct" = no proxy.
	ProxyMode     string    `json:"proxy_mode"`
	ProxyURL      string    `json:"proxy_url"`
	ProxyUsername string    `json:"proxy_username"`
	ProxyPassword string    `json:"-"`
	NoProxy       string    `json:"no_proxy"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type UpgradeJob struct {
	ID               string     `gorm:"primaryKey" json:"id"`
	ClusterID        string     `gorm:"not null;index" json:"cluster_id"`
	Cluster          Cluster    `gorm:"foreignKey:ClusterID" json:"cluster,omitempty"`
	Strategy         string     `gorm:"not null" json:"strategy"` // rolling, canary
	Distro           string     `json:"distro"`                   // rke2, k3s, k0s, k8s
	Method           string     `json:"method"`                   // suc, kubeadm, k0s
	NodeProgress     string     `json:"node_progress"`            // JSON []NodeProgress
	Options          string     `json:"options"`                  // JSON upgrade.Options (rollout, drain, scheduling, images)
	CurrentVersion   string     `json:"current_version"`
	TargetVersion    string     `gorm:"not null" json:"target_version"`
	Status           string     `gorm:"not null;default:pending_approval" json:"status"`
	PreflightStatus  string     `json:"preflight_status"`  // pass, fail, skipped
	PreflightResults string     `json:"preflight_results"` // JSON array
	CreatedBy        string     `json:"created_by"`
	ApprovedBy       string     `json:"approved_by"`
	ApprovalComment  string     `json:"approval_comment"`
	ErrorMessage     string     `json:"error_message"`
	HealthStatus     string     `json:"health_status"`         // healthy, degraded, skipped ("" = not run yet)
	HealthReport     string     `json:"health_report"`         // JSON health.Report
	BatchID          string     `gorm:"index" json:"batch_id"` // set when the job belongs to a batch upgrade
	RunnerID         string     `json:"runner_id"`             // Kubetide replica executing the job
	HeartbeatAt      *time.Time `json:"heartbeat_at"`          // refreshed while the job runs
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	ApprovedAt       *time.Time `json:"approved_at"`
	StartedAt        *time.Time `json:"started_at"`
	CompletedAt      *time.Time `json:"completed_at"`
}

// UpgradeBatch upgrades several clusters in waves: all clusters of a wave run in parallel,
// the next wave only starts when the previous one finished (and, with StopOnFailure, succeeded).
type UpgradeBatch struct {
	ID              string             `gorm:"primaryKey" json:"id"`
	Name            string             `gorm:"not null" json:"name"`
	Status          string             `gorm:"not null;default:pending_approval" json:"status"`
	Strategy        string             `json:"strategy"`
	Options         string             `json:"options"`         // JSON upgrade.Options applied to every job
	StopOnFailure   bool               `json:"stop_on_failure"` // a failed or degraded cluster stops later waves
	WaveApproval    string             `json:"wave_approval"`   // auto | manual (pause before each next wave)
	MaxParallel     int                `json:"max_parallel"`    // clusters upgraded at once within a wave (0 = all)
	CurrentWave     int                `json:"current_wave"`
	CreatedBy       string             `json:"created_by"`
	ApprovedBy      string             `json:"approved_by"`
	ApprovalComment string             `json:"approval_comment"`
	ErrorMessage    string             `json:"error_message"`
	Items           []UpgradeBatchItem `gorm:"foreignKey:BatchID" json:"items"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
	ApprovedAt      *time.Time         `json:"approved_at"`
	StartedAt       *time.Time         `json:"started_at"`
	CompletedAt     *time.Time         `json:"completed_at"`
}

type UpgradeBatchItem struct {
	ID             string    `gorm:"primaryKey" json:"id"`
	BatchID        string    `gorm:"not null;index" json:"batch_id"`
	ClusterID      string    `gorm:"not null" json:"cluster_id"`
	Cluster        Cluster   `gorm:"foreignKey:ClusterID" json:"cluster,omitempty"`
	Wave           int       `json:"wave"`
	Position       int       `json:"position"`
	CurrentVersion string    `json:"current_version"`
	TargetVersion  string    `json:"target_version"`
	JobID          string    `json:"job_id"`
	Status         string    `json:"status"` // waiting, running, completed, degraded, failed, skipped
	Message        string    `json:"message"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Batch status values
const (
	BatchPendingApproval = "pending_approval"
	BatchRejected        = "rejected"
	BatchRunning         = "running"
	BatchPaused          = "paused" // waiting for an operator to start the next wave
	BatchCompleted       = "completed"
	BatchFailed          = "failed"
	BatchCancelled       = "cancelled"
)

// Batch item status values
const (
	ItemWaiting   = "waiting"
	ItemRunning   = "running"
	ItemCompleted = "completed"
	ItemDegraded  = "degraded" // upgraded, but the post-upgrade health check found regressions
	ItemFailed    = "failed"
	ItemSkipped   = "skipped"
)

// UpgradeStatus values
const (
	StatusPendingApproval = "pending_approval"
	StatusApproved        = "approved"
	StatusRejected        = "rejected"
	StatusInProgress      = "in_progress"
	StatusCompleted       = "completed"
	StatusFailed          = "failed"
	StatusRollingBack     = "rolling_back"
	StatusRolledBack      = "rolled_back"
)

// Strategy values
const (
	StrategyRolling = "rolling"
	StrategyCanary  = "canary"
)

type Registry struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	Name      string    `gorm:"uniqueIndex;not null" json:"name"`
	URL       string    `gorm:"not null" json:"url"`
	Username  string    `json:"username"`
	Password  string    `json:"-"`
	Insecure  bool      `json:"insecure"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type UpgradeLog struct {
	ID           uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UpgradeJobID string    `gorm:"not null;index" json:"upgrade_job_id"`
	Level        string    `json:"level"` // info, warn, error
	Source       string    `json:"source"`
	Message      string    `json:"message"`
	CreatedAt    time.Time `json:"created_at"`
}

// Replica is one running Kubetide instance; LastSeen is its heartbeat.
type Replica struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	Addr      string    `json:"addr"` // internal base URL other replicas use to reach it
	StartedAt time.Time `json:"started_at"`
	LastSeen  time.Time `gorm:"index" json:"last_seen"`
}

// Lease gives one replica exclusive ownership of a named task until ExpiresAt.
type Lease struct {
	Name      string    `gorm:"primaryKey"`
	Holder    string    `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null"`
}

// AgentSession records which replica holds a cluster agent's tunnel.
type AgentSession struct {
	ClusterID    string    `gorm:"primaryKey" json:"cluster_id"`
	ReplicaID    string    `json:"replica_id"`
	AgentVersion string    `json:"agent_version"`
	RemoteAddr   string    `json:"remote_addr"`
	ConnectedAt  time.Time `json:"connected_at"`
	LastSeen     time.Time `json:"last_seen"`
}

// Setting is one admin-editable application setting, stored as JSON.
type Setting struct {
	Key       string    `gorm:"primaryKey" json:"key"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
}

// AuditEvent records who did what, from where, and whether it worked.
type AuditEvent struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Time       time.Time `gorm:"index" json:"time"`
	User       string    `gorm:"index" json:"user"`
	Role       string    `json:"role"`
	Source     string    `json:"source"` // local, ldap, oidc
	Action     string    `gorm:"index" json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `gorm:"index" json:"target_id"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Status     int       `json:"status"`
	Success    bool      `json:"success"`
	IP         string    `json:"ip"`
	Detail     string    `json:"detail"`
}

// NotificationChannel is a destination for event notifications.
type NotificationChannel struct {
	ID          string     `gorm:"primaryKey" json:"id"`
	Name        string     `gorm:"not null" json:"name"`
	Type        string     `gorm:"not null" json:"type"` // slack, teams, email, webhook
	Config      string     `json:"-"`                    // JSON, type specific (contains secrets)
	Events      string     `json:"-"`                    // JSON []string; empty = all
	MinSeverity string     `json:"min_severity"`         // info, warning, critical
	Enabled     bool       `json:"enabled"`
	LastSent    *time.Time `json:"last_sent"`
	LastError   string     `json:"last_error"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}
