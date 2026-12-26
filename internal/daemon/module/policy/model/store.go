// Package model persists runtime settings, resource policies, and audit trails.
package model

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	"github.com/xy200303/runbox/internal/daemon/module/policy/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type settingsRow struct {
	ID                     int `gorm:"primaryKey;autoIncrement:false"`
	RetentionSeconds       *int
	SweepIntervalSeconds   *int
	MinFreeBytes           *int
	MinFreeInodes          *int
	MaxConcurrency         *int
	MaxIdentityConcurrency *int
	MaxQueue               *int
}

func (settingsRow) TableName() string { return "runtime_settings" }

type policyRow struct {
	Target    string `gorm:"primaryKey"`
	Namespace string `gorm:"index"`
	Subject   string
	Fields    sandbox.PolicyValues `gorm:"serializer:json"`
}

func (policyRow) TableName() string { return "resource_policies" }

type Store struct {
	db *gorm.DB
}

var _ service.Store = (*Store)(nil)

func New(dbStore *database.Store) (*Store, error) {
	return NewWithDB(dbStore.DB())
}

func NewWithDB(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&settingsRow{}, &policyRow{}, &database.AuditRow{}); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) LoadState() (contract.Overrides, map[admission.Scope]sandbox.PolicyValues, error) {
	var cur settingsRow
	err := s.db.Where("id = ?", 1).First(&cur).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return contract.Overrides{}, nil, err
	}
	ov := contract.Overrides{
		RetentionSeconds:       cur.RetentionSeconds,
		SweepIntervalSeconds:   cur.SweepIntervalSeconds,
		MinFreeBytes:           cur.MinFreeBytes,
		MinFreeInodes:          cur.MinFreeInodes,
		MaxConcurrency:         cur.MaxConcurrency,
		MaxIdentityConcurrency: cur.MaxIdentityConcurrency,
		MaxQueue:               cur.MaxQueue,
	}

	var rows []policyRow
	if err := s.db.Find(&rows).Error; err != nil {
		return contract.Overrides{}, nil, err
	}
	policies := make(map[admission.Scope]sandbox.PolicyValues, len(rows))
	for _, row := range rows {
		t := admission.Scope{Namespace: row.Namespace, Key: row.Subject}
		if t.Target() != row.Target || (t.Namespace != "" && !sandbox.ValidNamespace(t.Namespace)) || (t.Key != "" && !sandbox.ValidKey(t.Key)) {
			return contract.Overrides{}, nil, errors.New("invalid stored policy target")
		}
		for k, n := range row.Fields {
			if err := admission.ValidateField(k, n); err != nil {
				return contract.Overrides{}, nil, err
			}
		}
		policies[t] = row.Fields
	}
	return ov, policies, nil
}

func toAuditRow(e contract.AuditEvent) database.AuditRow {
	return database.AuditRow{
		ID:          e.ID,
		CreatedAt:   e.CreatedAt,
		RequestID:   e.RequestID,
		Actor:       e.Actor,
		Action:      e.Action,
		Target:      e.Target,
		Group:       e.Group,
		Changes:     e.Changes,
		Replacement: e.Replacement,
		Namespaces:  e.Namespaces,
	}
}

func fromAuditRow(r database.AuditRow) contract.AuditEvent {
	return contract.AuditEvent{
		ID:          r.ID,
		CreatedAt:   r.CreatedAt,
		RequestID:   r.RequestID,
		Actor:       r.Actor,
		Action:      r.Action,
		Target:      r.Target,
		Group:       r.Group,
		Changes:     r.Changes,
		Replacement: r.Replacement,
		Namespaces:  r.Namespaces,
	}
}

func (s *Store) SaveOverrides(ctx context.Context, next contract.Overrides, audit contract.AuditEvent) error {
	row := settingsRow{
		ID:                     1,
		RetentionSeconds:       next.RetentionSeconds,
		SweepIntervalSeconds:   next.SweepIntervalSeconds,
		MinFreeBytes:           next.MinFreeBytes,
		MinFreeInodes:          next.MinFreeInodes,
		MaxConcurrency:         next.MaxConcurrency,
		MaxIdentityConcurrency: next.MaxIdentityConcurrency,
		MaxQueue:               next.MaxQueue,
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		return database.RecordAudit(tx, toAuditRow(audit))
	})
}

func (s *Store) SavePolicy(ctx context.Context, scope admission.Scope, next sandbox.PolicyValues, audit contract.AuditEvent) error {
	rec := policyRow{Target: scope.Target(), Namespace: scope.Namespace, Subject: scope.Key, Fields: next}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(next) == 0 {
			if err := tx.Delete(&rec).Error; err != nil {
				return err
			}
		} else if err := tx.Save(&rec).Error; err != nil {
			return err
		}
		return database.RecordAudit(tx, toAuditRow(audit))
	})
}

func (s *Store) RecordAudit(ctx context.Context, e contract.AuditEvent) error {
	return database.RecordAudit(s.db.WithContext(ctx), toAuditRow(e))
}

func (s *Store) ListAudit(ctx context.Context, covers func([]string) bool, limit int) ([]contract.AuditEvent, error) {
	return s.ListAuditScoped(ctx, func(_ string, ns []string) bool {
		return covers == nil || covers(ns)
	}, limit)
}

func (s *Store) ListAuditScoped(ctx context.Context, covers func(group string, namespaces []string) bool, limit int) ([]contract.AuditEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	events := make([]contract.AuditEvent, 0, limit)
	var before uint64
	for len(events) < limit {
		var page []database.AuditRow
		q := s.db.WithContext(ctx).Order("id DESC").Limit(limit)
		if before != 0 {
			q = q.Where("id < ?", before)
		}
		if err := q.Find(&page).Error; err != nil {
			return nil, err
		}
		for _, r := range page {
			if covers == nil || covers(r.Group, r.Namespaces) {
				events = append(events, fromAuditRow(r))
			}
			if len(events) == limit {
				break
			}
		}
		if len(page) < limit {
			break
		}
		before = page[len(page)-1].ID
	}
	return events, nil
}
