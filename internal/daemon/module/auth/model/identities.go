package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
)

type identityRow struct {
	Key          string    `gorm:"primaryKey;size:64"`
	Group        string    `gorm:"size:128;index;default:'default'"`
	Namespace    *string   `gorm:"size:128;index"`
	WorkspaceDir string    `gorm:"size:512"`
	UID          int64     `gorm:"uniqueIndex;not null"`
	CreatedAt    time.Time `gorm:"not null"`
	LastSeenAt   time.Time `gorm:"not null"`
}

func (identityRow) TableName() string { return "identities" }

func normalizeRecordGroup(g string) string {
	if g == "" {
		return contract.DefaultGroup
	}
	return g
}

func toIdentityRecord(r identityRow) contract.IdentityRecord {
	return contract.IdentityRecord{
		Key:          r.Key,
		Group:        normalizeRecordGroup(r.Group),
		Namespace:    r.Namespace,
		WorkspaceDir: r.WorkspaceDir,
		UID:          r.UID,
		CreatedAt:    r.CreatedAt,
		LastSeenAt:   r.LastSeenAt,
	}
}

func (s *Store) AllIdentities() ([]contract.IdentityRecord, error) {
	var rows []identityRow
	if err := s.db.Order("uid").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]contract.IdentityRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, toIdentityRecord(r))
	}
	return out, nil
}

func (s *Store) CreateIdentity(rec contract.IdentityRecord) error {
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.LastSeenAt.IsZero() {
		rec.LastSeenAt = rec.CreatedAt
	}
	row := identityRow{
		Key:          rec.Key,
		Group:        normalizeRecordGroup(rec.Group),
		Namespace:    rec.Namespace,
		WorkspaceDir: rec.WorkspaceDir,
		UID:          rec.UID,
		CreatedAt:    rec.CreatedAt,
		LastSeenAt:   rec.LastSeenAt,
	}
	return s.db.Create(&row).Error
}

func (s *Store) DeleteIdentity(key string) error {
	return s.db.Where("key = ?", key).Delete(&identityRow{}).Error
}

func (s *Store) GetIdentity(ctx context.Context, key string) (contract.IdentityRecord, error) {
	var r identityRow
	err := s.db.WithContext(ctx).Where("key = ?", key).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return contract.IdentityRecord{}, contract.ErrIdentityNotFound
	}
	return toIdentityRecord(r), err
}

func (s *Store) TouchIdentities(changed map[string]time.Time) error {
	if len(changed) == 0 {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for key, when := range changed {
			if err := tx.Model(&identityRow{}).Where("key = ? AND last_seen_at < ?", key, when).Update("last_seen_at", when).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) visibleIdentities(ctx context.Context, groups []string, namespaces []string) *gorm.DB {
	q := s.db.WithContext(ctx).Model(&identityRow{})
	if groups != nil {
		if slices.Contains(groups, contract.DefaultGroup) {
			q = q.Where(`("group" IN ? OR "group" = '' OR "group" IS NULL)`, groups)
		} else {
			q = q.Where(`"group" IN ?`, groups)
		}
	}
	switch {
	case namespaces == nil:
		return q
	case len(namespaces) == 1 && namespaces[0] == "":
		return q.Where("namespace IS NULL")
	default:
		return q.Where("namespace IN ?", namespaces)
	}
}

func (s *Store) NamespaceCounts(ctx context.Context, scope []string) ([]contract.NamespaceCount, error) {
	return s.NamespaceCountsScoped(ctx, nil, scope)
}

func (s *Store) NamespaceCountsScoped(ctx context.Context, groups []string, namespaces []string) ([]contract.NamespaceCount, error) {
	var rows []contract.NamespaceCount
	err := s.visibleIdentities(ctx, groups, namespaces).
		Select(`COALESCE(NULLIF("group", ''), 'default') AS "group", namespace, COUNT(*) AS total`).
		Group(`COALESCE(NULLIF("group", ''), 'default'), namespace`).
		Scan(&rows).Error
	return rows, err
}

func (s *Store) IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]contract.IdentityRecord, error) {
	return s.IdentityPageScoped(ctx, nil, scope, after, limit)
}

func (s *Store) IdentityPageScoped(ctx context.Context, groups []string, namespaces []string, after string, limit int) ([]contract.IdentityRecord, error) {
	var rows []identityRow
	q := s.visibleIdentities(ctx, groups, namespaces)
	if after != "" {
		q = q.Where("key > ?", after)
	}
	if err := q.Order("key").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]contract.IdentityRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, toIdentityRecord(r))
	}
	return out, nil
}

func (s *Store) GroupCounts(ctx context.Context) (map[string]int, error) {
	var rows []struct {
		Group string
		Total int
	}
	err := s.db.WithContext(ctx).Model(&identityRow{}).
		Select(`COALESCE(NULLIF("group", ''), 'default') AS "group", COUNT(*) AS total`).
		Group(`COALESCE(NULLIF("group", ''), 'default')`).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[normalizeRecordGroup(r.Group)] = r.Total
	}
	return out, nil
}
