package store

import (
	"time"

	"gorm.io/gorm"
)

// Cluster operations

func (s *Store) CreateCluster(c *Cluster) error {
	return s.db.Create(c).Error
}

func (s *Store) ListClusters() ([]Cluster, error) {
	var clusters []Cluster
	return clusters, s.db.Order("created_at desc").Find(&clusters).Error
}

func (s *Store) GetCluster(id string) (*Cluster, error) {
	var c Cluster
	return &c, s.db.First(&c, "id = ?", id).Error
}

func (s *Store) GetClusterByName(name string) (*Cluster, error) {
	var c Cluster
	return &c, s.db.First(&c, "name = ?", name).Error
}

func (s *Store) UpdateCluster(c *Cluster) error {
	return s.db.Save(c).Error
}

func (s *Store) DeleteCluster(id string) error {
	return s.db.Delete(&Cluster{}, "id = ?", id).Error
}

// UpgradeJob operations

func (s *Store) CreateUpgradeJob(j *UpgradeJob) error {
	return s.db.Create(j).Error
}

func (s *Store) GetUpgradeJob(id string) (*UpgradeJob, error) {
	var j UpgradeJob
	return &j, s.db.Preload("Cluster").First(&j, "id = ?", id).Error
}

func (s *Store) ListUpgradeJobs(clusterID string) ([]UpgradeJob, error) {
	var jobs []UpgradeJob
	q := s.db.Preload("Cluster").Order("created_at desc")
	if clusterID != "" {
		q = q.Where("cluster_id = ?", clusterID)
	}
	return jobs, q.Find(&jobs).Error
}

func (s *Store) UpdateUpgradeJob(j *UpgradeJob) error {
	return s.db.Save(j).Error
}

func (s *Store) UpdateJobStatus(id, status string) error {
	updates := map[string]interface{}{"status": status}
	if status == StatusInProgress {
		now := time.Now()
		updates["started_at"] = now
	}
	if status == StatusCompleted || status == StatusFailed || status == StatusRolledBack {
		now := time.Now()
		updates["completed_at"] = now
	}
	return s.db.Model(&UpgradeJob{}).Where("id = ?", id).Updates(updates).Error
}

func (s *Store) UpdateNodeProgress(id, progressJSON string) error {
	return s.db.Model(&UpgradeJob{}).Where("id = ?", id).Update("node_progress", progressJSON).Error
}

// FailJob marks a job failed with a reason and completion time.
func (s *Store) FailJob(id, reason string) error {
	return s.db.Model(&UpgradeJob{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status": StatusFailed, "error_message": reason, "completed_at": time.Now(),
	}).Error
}

func (s *Store) ListApprovedJobs() ([]UpgradeJob, error) {
	var jobs []UpgradeJob
	return jobs, s.db.Preload("Cluster").Where("status = ?", StatusApproved).Find(&jobs).Error
}

func (s *Store) ListInProgressJobs() ([]UpgradeJob, error) {
	var jobs []UpgradeJob
	return jobs, s.db.Preload("Cluster").Where("status = ?", StatusInProgress).Find(&jobs).Error
}

// UpgradeLog operations

func (s *Store) AppendLog(jobID, level, source, message string) error {
	return s.db.Create(&UpgradeLog{
		UpgradeJobID: jobID,
		Level:        level,
		Source:       source,
		Message:      message,
	}).Error
}

func (s *Store) GetLogs(jobID string) ([]UpgradeLog, error) {
	var logs []UpgradeLog
	return logs, s.db.Where("upgrade_job_id = ?", jobID).Order("id asc").Find(&logs).Error
}

// Registry operations

func (s *Store) CreateRegistry(r *Registry) error {
	return s.db.Create(r).Error
}

func (s *Store) ListRegistries() ([]Registry, error) {
	var regs []Registry
	return regs, s.db.Order("created_at desc").Find(&regs).Error
}

func (s *Store) GetRegistry(id string) (*Registry, error) {
	var r Registry
	return &r, s.db.First(&r, "id = ?", id).Error
}

func (s *Store) DeleteRegistry(id string) error {
	return s.db.Delete(&Registry{}, "id = ?", id).Error
}

// DB returns the underlying gorm.DB for advanced queries
func (s *Store) DB() *gorm.DB {
	return s.db
}
