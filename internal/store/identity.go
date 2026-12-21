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

// Touch updates last_seen_at for one identity.
func (s *Store) Touch(key string) error {
	return s.db.Model(&Identity{}).
		Where("key = ?", key).
		Update("last_seen_at", time.Now().UTC()).Error
}

// ErrNotFound is returned by Get for an unknown identity.
var ErrNotFound = errors.New("identity not found")
