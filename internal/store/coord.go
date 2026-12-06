package store

import (
	"time"

	"gorm.io/gorm/clause"
)

// ── replicas ─────────────────────────────────────────────────────────────────

func (s *Store) HeartbeatReplica(r *Replica) error {
	r.LastSeen = time.Now()
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"addr", "last_seen"}),
	}).Create(r).Error
}

func (s *Store) LiveReplicas(maxAge time.Duration) ([]Replica, error) {
	var rs []Replica
	return rs, s.db.Where("last_seen > ?", time.Now().Add(-maxAge)).Order("id").Find(&rs).Error
}

func (s *Store) GetReplica(id string) (*Replica, error) {
	var r Replica
	return &r, s.db.First(&r, "id = ?", id).Error
}

func (s *Store) DeleteReplica(id string) error {
	return s.db.Delete(&Replica{}, "id = ?", id).Error
}

// ── leases ───────────────────────────────────────────────────────────────────

// TryLease takes or renews the named lease for holder. It succeeds when nobody holds it,
// holder already holds it, or the previous holder's lease expired. Safe across replicas:
// both statements are single atomic writes.
func (s *Store) TryLease(name, holder string, ttl time.Duration) bool {
	now := time.Now()
	res := s.db.Model(&Lease{}).
		Where("name = ? AND (holder = ? OR expires_at < ?)", name, holder, now).
		Updates(map[string]interface{}{"holder": holder, "expires_at": now.Add(ttl)})
	if res.Error == nil && res.RowsAffected == 1 {
		return true
	}
	res = s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Lease{Name: name, Holder: holder, ExpiresAt: now.Add(ttl)})
	return res.Error == nil && res.RowsAffected == 1
}

func (s *Store) ReleaseLease(name, holder string) {
	s.db.Where("name = ? AND holder = ?", name, holder).Delete(&Lease{})
}

// ── job ownership ────────────────────────────────────────────────────────────

// ClaimJob atomically moves an approved job to in_progress for one replica. Only one
// replica can win, so a job never runs twice.
func (s *Store) ClaimJob(id, runner string) bool {
	now := time.Now()
	res := s.db.Model(&UpgradeJob{}).
		Where("id = ? AND status = ?", id, StatusApproved).
		Updates(map[string]interface{}{"status": StatusInProgress, "runner_id": runner, "heartbeat_at": now, "started_at": now})
	return res.Error == nil && res.RowsAffected == 1
}

// HeartbeatJob refreshes a running job's heartbeat and returns its current status, so the
// runner notices a cancel issued through any replica.
func (s *Store) HeartbeatJob(id, runner string) (string, error) {
	now := time.Now()
	if err := s.db.Model(&UpgradeJob{}).Where("id = ? AND runner_id = ?", id, runner).Update("heartbeat_at", now).Error; err != nil {
		return "", err
	}
	var j UpgradeJob
	if err := s.db.Select("status").First(&j, "id = ?", id).Error; err != nil {
		return "", err
	}
	return j.Status, nil
}

// FailOrphanedJobs fails running jobs whose runner is gone: jobs whose heartbeat stopped
// before staleBefore, and — when ownRunner is set (a replica that just started) — jobs that
// replica owned before restarting or that have no owner (started by an older version).
func (s *Store) FailOrphanedJobs(ownRunner string, staleBefore time.Time) ([]UpgradeJob, error) {
	var jobs []UpgradeJob
	cond := s.db.Where("heartbeat_at IS NULL OR heartbeat_at < ?", staleBefore)
	if ownRunner != "" {
		cond = cond.Or("runner_id = ? OR runner_id = '' OR runner_id IS NULL", ownRunner)
	}
	q := s.db.Where("status = ?", StatusInProgress).Where(cond)
	if err := q.Find(&jobs).Error; err != nil {
		return nil, err
	}
	var failed []UpgradeJob
	for _, j := range jobs {
		res := s.db.Model(&UpgradeJob{}).Where("id = ? AND status = ?", j.ID, StatusInProgress).
			Updates(map[string]interface{}{"status": StatusFailed, "completed_at": time.Now(),
				"error_message": "the Kubetide replica running this upgrade stopped; check the cluster and retry"})
		if res.RowsAffected == 1 {
			failed = append(failed, j)
		}
	}
	return failed, nil
}

// ── agent sessions ───────────────────────────────────────────────────────────

func (s *Store) SaveAgentSession(a *AgentSession) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(a).Error
}

func (s *Store) TouchAgentSession(clusterID, replicaID string) {
	s.db.Model(&AgentSession{}).Where("cluster_id = ? AND replica_id = ?", clusterID, replicaID).Update("last_seen", time.Now())
}

func (s *Store) GetAgentSession(clusterID string) (*AgentSession, error) {
	var a AgentSession
	return &a, s.db.First(&a, "cluster_id = ?", clusterID).Error
}

func (s *Store) ListAgentSessions() ([]AgentSession, error) {
	var as []AgentSession
	return as, s.db.Find(&as).Error
}

// DeleteAgentSession removes the session only if it still belongs to replicaID (a newer
// connection on another replica must not be dropped).
func (s *Store) DeleteAgentSession(clusterID, replicaID string) {
	s.db.Where("cluster_id = ? AND replica_id = ?", clusterID, replicaID).Delete(&AgentSession{})
}

// ── logs ─────────────────────────────────────────────────────────────────────

// LogsAfter returns a job's log lines with id > afterID, so log viewers connected to any
// replica can follow a job running on another one.
func (s *Store) LogsAfter(jobID string, afterID uint) ([]UpgradeLog, error) {
	var logs []UpgradeLog
	return logs, s.db.Where("upgrade_job_id = ? AND id > ?", jobID, afterID).Order("id asc").Limit(1000).Find(&logs).Error
}

// AppendLogEntry stores a log line and returns it with its id.
func (s *Store) AppendLogEntry(jobID, level, source, message string) (*UpgradeLog, error) {
	l := &UpgradeLog{UpgradeJobID: jobID, Level: level, Source: source, Message: message}
	return l, s.db.Create(l).Error
}
