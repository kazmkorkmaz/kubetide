package seed

import (
	"time"

	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/store"
)

func Run(s *store.Store) error {
	clusters, err := s.ListClusters()
	if err != nil || len(clusters) > 0 {
		return err // already seeded or error
	}

	now := time.Now()

	// --- Clusters ---
	prodID := uuid.NewString()
	stagingID := uuid.NewString()
	devID := uuid.NewString()

	clusterDefs := []store.Cluster{
		{
			ID:          prodID,
			Name:        "prod-tr-west-1",
			APIEndpoint: "https://10.10.1.10:6443",
			CACert:      "",
			Token:       "eyJhbGciOiJSUzI1NiIsImtpZCI6InByb2Qta2V5In0.example-prod-token",
			CreatedAt:   now.Add(-30 * 24 * time.Hour),
			UpdatedAt:   now.Add(-30 * 24 * time.Hour),
		},
		{
			ID:          stagingID,
			Name:        "staging-eu-central",
			APIEndpoint: "https://10.20.1.10:6443",
			CACert:      "",
			Token:       "eyJhbGciOiJSUzI1NiIsImtpZCI6InN0YWdpbmcta2V5In0.example-staging-token",
			CreatedAt:   now.Add(-15 * 24 * time.Hour),
			UpdatedAt:   now.Add(-15 * 24 * time.Hour),
		},
		{
			ID:          devID,
			Name:        "dev-local",
			APIEndpoint: "https://192.168.1.100:6443",
			CACert:      "",
			Token:       "eyJhbGciOiJSUzI1NiIsImtpZCI6ImRldi1rZXkifQ.example-dev-token",
			CreatedAt:   now.Add(-7 * 24 * time.Hour),
			UpdatedAt:   now.Add(-7 * 24 * time.Hour),
		},
	}

	for i := range clusterDefs {
		if err := s.CreateCluster(&clusterDefs[i]); err != nil {
			return err
		}
	}

	// --- Upgrade Jobs ---
	job1ID := uuid.NewString() // prod - completed
	job2ID := uuid.NewString() // prod - completed (older)
	job3ID := uuid.NewString() // staging - failed
	job4ID := uuid.NewString() // staging - pending approval
	job5ID := uuid.NewString() // dev - rejected

	t1Started := ptrTime(now.Add(-20 * 24 * time.Hour))
	t1Completed := ptrTime(now.Add(-20*24*time.Hour + 2*time.Hour))

	t2Started := ptrTime(now.Add(-10 * 24 * time.Hour))
	t2Completed := ptrTime(now.Add(-10*24*time.Hour + 3*time.Hour))

	t3Started := ptrTime(now.Add(-3 * 24 * time.Hour))
	t3Completed := ptrTime(now.Add(-3*24*time.Hour + 25*time.Minute))

	jobs := []store.UpgradeJob{
		{
			ID:               job1ID,
			ClusterID:        prodID,
			Strategy:         store.StrategyRolling,
			CurrentVersion:   "v1.28.5+rke2r1",
			TargetVersion:    "v1.29.4+rke2r1",
			Status:           store.StatusCompleted,
			PreflightStatus:  "pass",
			PreflightResults: preflightPass(),
			CreatedBy:        "admin",
			ApprovedBy:       "admin",
			ApprovalComment:  "Scheduled maintenance window. All teams notified.",
			CreatedAt:        now.Add(-21 * 24 * time.Hour),
			UpdatedAt:        *t1Completed,
			StartedAt:        t1Started,
			CompletedAt:      t1Completed,
		},
		{
			ID:               job2ID,
			ClusterID:        prodID,
			Strategy:         store.StrategyRolling,
			CurrentVersion:   "v1.29.4+rke2r1",
			TargetVersion:    "v1.30.2+rke2r1",
			Status:           store.StatusCompleted,
			PreflightStatus:  "pass",
			PreflightResults: preflightPass(),
			CreatedBy:        "admin",
			ApprovedBy:       "admin",
			ApprovalComment:  "Q3 upgrade cycle.",
			CreatedAt:        now.Add(-11 * 24 * time.Hour),
			UpdatedAt:        *t2Completed,
			StartedAt:        t2Started,
			CompletedAt:      t2Completed,
		},
		{
			ID:               job3ID,
			ClusterID:        stagingID,
			Strategy:         store.StrategyCanary,
			CurrentVersion:   "v1.29.4+rke2r1",
			TargetVersion:    "v1.31.0+rke2r1",
			Status:           store.StatusFailed,
			PreflightStatus:  "pass",
			PreflightResults: preflightPass(),
			CreatedBy:        "admin",
			ApprovedBy:       "admin",
			ApprovalComment:  "Testing v1.31 on staging first.",
			ErrorMessage:     "agent upgrade timeout or error: timeout waiting for plan ktide-agent-" + job3ID[:8],
			CreatedAt:        now.Add(-4 * 24 * time.Hour),
			UpdatedAt:        *t3Completed,
			StartedAt:        t3Started,
			CompletedAt:      t3Completed,
		},
		{
			ID:               job4ID,
			ClusterID:        stagingID,
			Strategy:         store.StrategyRolling,
			CurrentVersion:   "v1.29.4+rke2r1",
			TargetVersion:    "v1.30.2+rke2r1",
			Status:           store.StatusPendingApproval,
			PreflightStatus:  "pass",
			PreflightResults: preflightPass(),
			CreatedBy:        "admin",
			CreatedAt:        now.Add(-2 * time.Hour),
			UpdatedAt:        now.Add(-2 * time.Hour),
		},
		{
			ID:               job5ID,
			ClusterID:        devID,
			Strategy:         store.StrategyRolling,
			CurrentVersion:   "v1.28.5+rke2r1",
			TargetVersion:    "v1.31.0+rke2r1",
			Status:           store.StatusRejected,
			PreflightStatus:  "fail",
			PreflightResults: preflightFail(),
			CreatedBy:        "admin",
			ApprovedBy:       "admin",
			ApprovalComment:  "Skip 2 minor versions not recommended. Upgrade incrementally.",
			CreatedAt:        now.Add(-5 * 24 * time.Hour),
			UpdatedAt:        now.Add(-5 * 24 * time.Hour),
		},
	}

	for i := range jobs {
		if err := s.CreateUpgradeJob(&jobs[i]); err != nil {
			return err
		}
	}

	// --- Logs ---
	seedLogs(s, job1ID, job2ID, job3ID)

	return nil
}

func seedLogs(s *store.Store, job1, job2, job3 string) {
	// job1 - successful prod upgrade
	logLines := []struct{ jobID, level, source, msg string }{
		{job1, "info", "engine", "Starting upgrade to v1.29.4+rke2r1 using rolling strategy"},
		{job1, "info", "engine", "Labeling control-plane nodes for upgrade..."},
		{job1, "info", "engine", "Creating server upgrade plan (concurrency=1)..."},
		{job1, "info", "suc", "Plan ktide-server status: in_progress"},
		{job1, "info", "suc", "Plan ktide-server status: in_progress"},
		{job1, "info", "suc", "Plan ktide-server status: complete"},
		{job1, "info", "engine", "Server nodes upgraded successfully"},
		{job1, "info", "engine", "Labeling agent nodes for upgrade..."},
		{job1, "info", "engine", "Creating agent upgrade plan (concurrency=2)..."},
		{job1, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job1, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job1, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job1, "info", "suc", "Plan ktide-agent status: complete"},
		{job1, "info", "engine", "All nodes upgraded successfully!"},

		// job2 - another successful
		{job2, "info", "engine", "Starting upgrade to v1.30.2+rke2r1 using rolling strategy"},
		{job2, "info", "engine", "Labeling control-plane nodes for upgrade..."},
		{job2, "info", "engine", "Creating server upgrade plan (concurrency=1)..."},
		{job2, "info", "suc", "Plan ktide-server status: in_progress"},
		{job2, "info", "suc", "Plan ktide-server status: complete"},
		{job2, "info", "engine", "Server nodes upgraded successfully"},
		{job2, "info", "engine", "Labeling agent nodes for upgrade..."},
		{job2, "info", "engine", "Creating agent upgrade plan (concurrency=2)..."},
		{job2, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job2, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job2, "info", "suc", "Plan ktide-agent status: complete"},
		{job2, "info", "engine", "All nodes upgraded successfully!"},

		// job3 - failed staging
		{job3, "info", "engine", "Starting upgrade to v1.31.0+rke2r1 using canary strategy"},
		{job3, "info", "engine", "Labeling control-plane nodes for upgrade..."},
		{job3, "info", "engine", "Creating server upgrade plan (concurrency=1)..."},
		{job3, "info", "suc", "Plan ktide-server status: in_progress"},
		{job3, "info", "suc", "Plan ktide-server status: complete"},
		{job3, "info", "engine", "Server nodes upgraded successfully"},
		{job3, "info", "engine", "Labeling agent nodes for upgrade..."},
		{job3, "info", "engine", "Creating agent upgrade plan (concurrency=1)..."},
		{job3, "info", "suc", "Plan ktide-agent status: in_progress"},
		{job3, "warn", "suc", "Plan ktide-agent status: in_progress"},
		{job3, "warn", "suc", "Plan ktide-agent status: in_progress"},
		{job3, "warn", "suc", "Plan ktide-agent status: in_progress"},
		{job3, "warn", "suc", "Plan ktide-agent status: in_progress"},
		{job3, "error", "engine", "Upgrade failed: agent upgrade timeout or error: timeout waiting for plan"},
	}

	for _, l := range logLines {
		_ = s.AppendLog(l.jobID, l.level, l.source, l.msg)
	}
}

func preflightPass() string {
	return `[{"name":"All nodes ready","status":"pass","message":"All 5 nodes are ready"},{"name":"No critical pod failures","status":"pass","message":"No critical pod failures"},{"name":"Pod Disruption Budgets","status":"pass","message":"All 3 PDBs are healthy"},{"name":"System Upgrade Controller","status":"pass","message":"system-upgrade-controller is running"}]`
}

func preflightFail() string {
	return `[{"name":"All nodes ready","status":"fail","message":"Not ready nodes: [dev-worker-2]"},{"name":"No critical pod failures","status":"warn","message":"2 failed pods in system namespaces"},{"name":"Pod Disruption Budgets","status":"pass","message":"All 1 PDBs are healthy"},{"name":"System Upgrade Controller","status":"warn","message":"system-upgrade-controller not found. It will be installed automatically before upgrade."}]`
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
