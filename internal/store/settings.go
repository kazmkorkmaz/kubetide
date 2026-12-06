package store

import (
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetSetting decodes the setting into v. It reports false when the setting was never saved.
func (s *Store) GetSetting(key string, v interface{}) (bool, error) {
	var st Setting
	if err := s.db.First(&st, "key = ?", key).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, json.Unmarshal([]byte(st.Value), v)
}

func (s *Store) PutSetting(key string, v interface{}, user string) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&Setting{Key: key, Value: string(b), UpdatedAt: time.Now(), UpdatedBy: user}).Error
}

// SettingVersion is the newest update time of the given settings (to notice changes made
// through other replicas cheaply).
func (s *Store) SettingVersion(keys ...string) time.Time {
	var t struct{ Max *time.Time }
	s.db.Model(&Setting{}).Select("MAX(updated_at) AS max").Where("key IN ?", keys).Scan(&t)
	if t.Max == nil {
		return time.Time{}
	}
	return *t.Max
}

// ── audit ────────────────────────────────────────────────────────────────────

func (s *Store) AddAudit(e *AuditEvent) error {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	return s.db.Create(e).Error
}

type AuditQuery struct {
	User, Action, TargetID, Text string
	From, To                     time.Time
	OnlyFailed                   bool
	BeforeID                     uint
	Limit                        int
}

func (s *Store) ListAudit(q AuditQuery) ([]AuditEvent, error) {
	db := s.db.Model(&AuditEvent{})
	if q.User != "" {
		db = db.Where("\"user\" = ?", q.User)
	}
	if q.Action != "" {
		db = db.Where("action LIKE ?", q.Action+"%")
	}
	if q.TargetID != "" {
		db = db.Where("target_id = ?", q.TargetID)
	}
	if q.Text != "" {
		like := "%" + q.Text + "%"
		db = db.Where("(detail LIKE ? OR path LIKE ? OR \"user\" LIKE ?)", like, like, like)
	}
	if !q.From.IsZero() {
		db = db.Where("time >= ?", q.From)
	}
	if !q.To.IsZero() {
		db = db.Where("time <= ?", q.To)
	}
	if q.OnlyFailed {
		db = db.Where("success = ?", false)
	}
	if q.BeforeID > 0 {
		db = db.Where("id < ?", q.BeforeID)
	}
	if q.Limit <= 0 || q.Limit > 5000 {
		q.Limit = 100
	}
	var out []AuditEvent
	return out, db.Order("id desc").Limit(q.Limit).Find(&out).Error
}

// PruneAudit deletes events older than the cutoff.
func (s *Store) PruneAudit(before time.Time) int64 {
	return s.db.Where("time < ?", before).Delete(&AuditEvent{}).RowsAffected
}

// ── notification channels ────────────────────────────────────────────────────

func (s *Store) ListChannels() ([]NotificationChannel, error) {
	var cs []NotificationChannel
	return cs, s.db.Order("name").Find(&cs).Error
}

func (s *Store) GetChannel(id string) (*NotificationChannel, error) {
	var c NotificationChannel
	return &c, s.db.First(&c, "id = ?", id).Error
}

func (s *Store) SaveChannel(c *NotificationChannel) error { return s.db.Save(c).Error }

func (s *Store) DeleteChannel(id string) error {
	return s.db.Delete(&NotificationChannel{}, "id = ?", id).Error
}

func (s *Store) MarkChannel(id string, sentErr error) {
	upd := map[string]interface{}{"last_error": ""}
	if sentErr != nil {
		upd["last_error"] = sentErr.Error()
	} else {
		upd["last_sent"] = time.Now()
	}
	s.db.Model(&NotificationChannel{}).Where("id = ?", id).Updates(upd)
}
