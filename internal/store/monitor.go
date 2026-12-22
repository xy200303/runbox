package store

import (
	"context"

	"gorm.io/gorm"
)

func (s *Store) visibleIdentities(ctx context.Context, scope []string) *gorm.DB {
	q := s.db.WithContext(ctx).Model(&Identity{})
	switch {
	case scope == nil:
		return q
	case len(scope) == 1 && scope[0] == "":
		return q.Where("namespace IS NULL")
	default:
		return q.Where("namespace IN ?", scope)
	}
}

type NamespaceCount struct {
	Namespace *string
	Total     int
}

func (s *Store) NamespaceCounts(ctx context.Context, scope []string) ([]NamespaceCount, error) {
	var rows []NamespaceCount
	err := s.visibleIdentities(ctx, scope).Select("namespace, COUNT(*) AS total").Group("namespace").Scan(&rows).Error
	return rows, err
}

func (s *Store) IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]Identity, error) {
	var result []Identity
	q := s.visibleIdentities(ctx, scope)
	if after != "" {
		q = q.Where("key > ?", after)
	}
	err := q.Order("key").Limit(limit).Find(&result).Error
	return result, err
}
