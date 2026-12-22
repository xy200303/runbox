package store

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// Delete removes one identity row, which frees its UID for reuse.
func (s *Store) Delete(key string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Where("key = ?", key).Delete(&Identity{}).Error
}

// All returns every identity, ordered by UID.
func (s *Store) All() ([]Identity, error) {
	var identities []Identity
	if err := s.db.Order("uid").Find(&identities).Error; err != nil {
		return nil, err
	}
	return identities, nil
}

// Get returns one identity by key. A missing row returns ErrNotFound.
func (s *Store) Get(key string) (Identity, error) {
	var identity Identity
	err := s.db.Where("key = ?", key).First(&identity).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Identity{}, ErrNotFound
	}
	return identity, err
}

// Create stores a new identity. The caller owns UID allocation.
func (s *Store) Create(identity Identity) error {
	if identity.CreatedAt.IsZero() {
		identity.CreatedAt = time.Now().UTC()
	}
	if identity.LastSeenAt.IsZero() {
		identity.LastSeenAt = identity.CreatedAt
	}
	return s.db.Create(&identity).Error
}

// TouchBatch ignores stale flushes, including updates for a deleted and
// recreated identity whose last_seen_at already reflects the new assignment.
func (s *Store) TouchBatch(changed map[string]time.Time) error {
	if len(changed) == 0 {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for key, when := range changed {
			if err := tx.Model(&Identity{}).Where("key = ? AND last_seen_at < ?", key, when).Update("last_seen_at", when).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ErrNotFound is returned by Get for an unknown identity.
var ErrNotFound = errors.New("identity not found")
