package store

import (
	"fmt"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Store struct {
	db       *gorm.DB
	postgres bool
}

var allModels = []interface{}{
	&Cluster{}, &UpgradeJob{}, &UpgradeLog{}, &Registry{}, &UpgradeBatch{}, &UpgradeBatchItem{},
	&Replica{}, &Lease{}, &AgentSession{},
	&Setting{}, &AuditEvent{}, &NotificationChannel{},
}

// New opens the database. A postgres:// (or postgresql://) URL selects PostgreSQL, which is
// required to run several Kubetide replicas; anything else is a SQLite file path.
// migrationLockKey is the PostgreSQL advisory lock that serialises schema migrations.
const migrationLockKey = 0x6b75626574696465 // "kubetide"

func New(dsn string) (*Store, error) {
	var (
		dialector gorm.Dialector
		pg        bool
	)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		dialector, pg = postgres.Open(dsn), true
	} else {
		// WAL + busy timeout: readers never block the writer, and concurrent writers wait
		// instead of failing with "database is locked".
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dialector = sqlite.Open(dsn + sep + "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(0)")
	}

	var (
		db  *gorm.DB
		err error
	)
	// the database container may still be starting
	for attempt := 0; attempt < 30; attempt++ {
		db, err = gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return nil, err
	}
	if pg {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.SetMaxOpenConns(40)
			sqlDB.SetMaxIdleConns(10)
			sqlDB.SetConnMaxLifetime(30 * time.Minute)
		}
	} else if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1) // SQLite has a single writer; serialise in the pool instead of erroring
	}

	migrate := func(tx *gorm.DB) error { return tx.AutoMigrate(allModels...) }
	if pg {
		// Replicas starting together would race creating the same tables: one migrates
		// at a time (transaction-scoped lock, released on commit; PostgreSQL DDL is transactional).
		migrate = func(tx *gorm.DB) error {
			return tx.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", migrationLockKey).Error; err != nil {
					return err
				}
				return tx.AutoMigrate(allModels...)
			})
		}
	}
	if err := migrate(db); err != nil {
		return nil, err
	}
	// rows created before Mode existed are direct clusters
	db.Model(&Cluster{}).Where("mode IS NULL OR mode = ''").Update("mode", "direct")
	return &Store{db: db, postgres: pg}, nil
}

// IsPostgres reports whether the store can be shared by several replicas.
func (s *Store) IsPostgres() bool { return s.postgres }

// Empty reports whether no cluster has been registered yet.
func (s *Store) Empty() bool {
	var n int64
	s.db.Model(&Cluster{}).Count(&n)
	return n == 0
}

// CopyFrom copies every row of src into this (empty) store — used once to move an existing
// SQLite database to PostgreSQL.
func (s *Store) CopyFrom(src *Store) (map[string]int, error) {
	counts := map[string]int{}
	if src == nil {
		return counts, nil
	}
	var clusters []Cluster
	if err := src.db.Find(&clusters).Error; err != nil {
		return nil, err
	}
	// SQLite did not enforce foreign keys: leave out rows whose cluster, job or batch is gone
	clusterIDs := map[string]bool{}
	for _, c := range clusters {
		clusterIDs[c.ID] = true
	}
	var allJobs, jobs []UpgradeJob
	src.db.Omit("Cluster").Find(&allJobs)
	jobIDs := map[string]bool{}
	for _, j := range allJobs {
		if clusterIDs[j.ClusterID] {
			jobs = append(jobs, j)
			jobIDs[j.ID] = true
		}
	}
	var regs []Registry
	src.db.Find(&regs)
	var batches []UpgradeBatch
	src.db.Find(&batches)
	batchIDs := map[string]bool{}
	for _, b := range batches {
		batchIDs[b.ID] = true
	}
	var allItems, items []UpgradeBatchItem
	src.db.Find(&allItems)
	for _, it := range allItems {
		if clusterIDs[it.ClusterID] && batchIDs[it.BatchID] {
			if it.JobID != "" && !jobIDs[it.JobID] {
				it.JobID = ""
			}
			items = append(items, it)
		}
	}
	counts["skipped_orphans"] = len(allJobs) - len(jobs) + len(allItems) - len(items)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		for i := range clusters {
			if clusters[i].Mode == "" {
				clusters[i].Mode = "direct"
			}
			if err := tx.Create(&clusters[i]).Error; err != nil {
				return err
			}
		}
		for i := range jobs {
			jobs[i].Cluster = Cluster{}
			if err := tx.Omit("Cluster").Create(&jobs[i]).Error; err != nil {
				return err
			}
		}
		for i := range regs {
			if err := tx.Create(&regs[i]).Error; err != nil {
				return err
			}
		}
		for i := range batches {
			if err := tx.Omit("Items").Create(&batches[i]).Error; err != nil {
				return err
			}
		}
		for i := range items {
			if err := tx.Omit("Cluster").Create(&items[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	counts["clusters"], counts["jobs"], counts["registries"], counts["batches"] = len(clusters), len(jobs), len(regs), len(batches)

	// logs can be large: copy in pages
	var lastID uint
	for {
		var logs []UpgradeLog
		if err := src.db.Where("id > ?", lastID).Order("id").Limit(2000).Find(&logs).Error; err != nil || len(logs) == 0 {
			break
		}
		lastID = logs[len(logs)-1].ID
		kept := logs[:0]
		for _, l := range logs {
			if jobIDs[l.UpgradeJobID] {
				kept = append(kept, l)
			}
		}
		if len(kept) == 0 {
			continue
		}
		if err := s.db.CreateInBatches(kept, 500).Error; err != nil {
			return counts, fmt.Errorf("logs: %w", err)
		}
		counts["logs"] += len(kept)
	}
	if s.postgres {
		// keep the log id sequence ahead of the copied ids
		s.db.Exec(`SELECT setval(pg_get_serial_sequence('upgrade_logs','id'), COALESCE((SELECT MAX(id) FROM upgrade_logs), 1))`)
	}
	return counts, nil
}
