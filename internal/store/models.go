package store

import (
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// Identity is one persisted caller identity.
type Identity struct {
	Key        string    `gorm:"primaryKey;size:64"`
	Namespace  *string   `gorm:"size:128;index"`
	UID        int64     `gorm:"uniqueIndex;not null"`
	CreatedAt  time.Time `gorm:"not null"`
	LastSeenAt time.Time `gorm:"not null"`
}

// FromSandbox builds the persisted record for an identity.
func FromSandbox(identity sandbox.Identity, uid int, key string) Identity {
	now := time.Now().UTC()
	var ns *string
	if identity.Namespace != "" {
		ns = &identity.Namespace
	}
	return Identity{
		Key:        key,
		Namespace:  ns,
		UID:        int64(uid),
		CreatedAt:  now,
		LastSeenAt: now,
	}
}
