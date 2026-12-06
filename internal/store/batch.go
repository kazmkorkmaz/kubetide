package store

import (
	"time"

	"gorm.io/gorm"
)

// UpdateJobHealth stores the post-upgrade health check result on a job.
func (s *Store) UpdateJobHealth(id, status, reportJSON string) error {
	return s.db.Model(&UpgradeJob{}).Where("id = ?", id).Updates(map[string]interface{}{
		"health_status": status, "health_report": reportJSON,
	}).Error
}

// HasRunningJob reports whether a cluster already has an upgrade that is approved, running
// or rolling back — two upgrades must never touch the same cluster at once.
func (s *Store) HasRunningJob(clusterID string) (bool, error) {
	var n int64
	err := s.db.Model(&UpgradeJob{}).
		Where("cluster_id = ? AND status IN ?", clusterID, []string{StatusApproved, StatusInProgress, StatusRollingBack}).
		Count(&n).Error
	return n > 0, err
}

func (s *Store) CreateBatch(b *UpgradeBatch) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		items := b.Items
		b.Items = nil
		if err := tx.Create(b).Error; err != nil {
			return err
		}
		for i := range items {
			if err := tx.Create(&items[i]).Error; err != nil {
				return err
			}
		}
		b.Items = items
		return nil
	})
}

func itemsOrder(db *gorm.DB) *gorm.DB {
	return db.Preload("Cluster").Order("wave asc, position asc")
}

func (s *Store) GetBatch(id string) (*UpgradeBatch, error) {
	var b UpgradeBatch
	return &b, s.db.Preload("Items", itemsOrder).First(&b, "id = ?", id).Error
}

func (s *Store) ListBatches() ([]UpgradeBatch, error) {
	var bs []UpgradeBatch
	return bs, s.db.Preload("Items", itemsOrder).Order("created_at desc").Find(&bs).Error
}

func (s *Store) ListBatchesByStatus(status string) ([]UpgradeBatch, error) {
	var bs []UpgradeBatch
	return bs, s.db.Preload("Items", itemsOrder).Where("status = ?", status).Find(&bs).Error
}

// SaveBatch updates the batch row only (not its items).
func (s *Store) SaveBatch(b *UpgradeBatch) error {
	return s.db.Omit("Items").Save(b).Error
}

func (s *Store) SaveBatchItem(it *UpgradeBatchItem) error {
	return s.db.Omit("Cluster").Save(it).Error
}

func (s *Store) SetBatchStatus(b *UpgradeBatch, status, msg string) error {
	b.Status = status
	if msg != "" {
		b.ErrorMessage = msg
	}
	now := time.Now()
	switch status {
	case BatchRunning:
		if b.StartedAt == nil {
			b.StartedAt = &now
		}
	case BatchCompleted, BatchFailed, BatchCancelled, BatchRejected:
		b.CompletedAt = &now
	}
	return s.SaveBatch(b)
}
