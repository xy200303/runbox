// Package model implements GORM persistence for cluster control-plane and worker membership tables.
package model

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// One durable decision per subject. The ownership update, audit and
// commit decision either all succeed or all roll back.
type migrationRow struct {
	Subject                                  string `gorm:"primaryKey"`
	ID                                       string `gorm:"uniqueIndex"`
	Source, SourceEpoch, Target, TargetEpoch string
	Phase                                    string
	Deadline                                 time.Time `gorm:"index"`
}

func (migrationRow) TableName() string { return "workspace_migrations" }

func (s *Store) StartMigration(ctx context.Context, x service.Migration) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := migrationRow(x)
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return sandbox.Conflict("migration_in_progress", "a migration is already pending for this workspace")
		}
		var a assignmentRow
		return tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&a, "subject = ? AND node_id = ? AND epoch = ?", x.Subject, x.Source, x.SourceEpoch).Error
	})
}

func (s *Store) DecideMigration(ctx context.Context, x service.Migration, actor, requestID string, n int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if x.Phase != service.Committed && x.Phase != service.Aborting {
			return fmt.Errorf("invalid migration decision")
		}
		r := tx.Model(&migrationRow{}).Where("subject = ? AND id = ? AND phase = ?", x.Subject, x.ID, service.Copying).
			Where("source = ? AND source_epoch = ? AND target = ? AND target_epoch = ?", x.Source, x.SourceEpoch, x.Target, x.TargetEpoch).
			Updates(map[string]any{"phase": x.Phase, "deadline": time.Now().Add(30 * time.Second)})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return fmt.Errorf("migration already decided")
		}
		if x.Phase == service.Aborting {
			return nil
		}
		var a assignmentRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&a, "subject = ? AND node_id = ? AND epoch = ?", x.Subject, x.Source, x.SourceEpoch).Error; err != nil {
			return err
		}
		r = tx.Model(&a).Where("node_id = ? AND epoch = ?", x.Source, x.SourceEpoch).Updates(map[string]any{"node_id": x.Target, "epoch": x.TargetEpoch, "receipt": "", "delivery": rand.Text(), "policy_failed": false})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return fmt.Errorf("assignment changed during migration")
		}
		ev := database.AuditRow{Actor: actor, RequestID: requestID, Action: "workspace.migrate", Target: x.Subject, Changes: fmt.Sprintf("from=%s to=%s bytes=%d", x.Source, x.Target, n)}
		if a.Namespace != "" {
			ev.Namespaces = []string{a.Namespace}
		}
		return database.RecordAudit(tx, ev)
	})
}

func (s *Store) PendingMigrations(ctx context.Context, now time.Time) ([]service.Migration, error) {
	var rows []service.Migration
	err := s.db.WithContext(ctx).Model(&migrationRow{}).Where("deadline <= ?", now).Order("deadline").Find(&rows).Error
	return rows, err
}
func (s *Store) ForgetMigration(ctx context.Context, x service.Migration) error {
	return s.db.WithContext(ctx).Where("subject = ? AND id = ? AND phase = ?", x.Subject, x.ID, x.Phase).Delete(&migrationRow{}).Error
}
