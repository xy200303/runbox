// Package audit stores management activity in the transaction that changed state.
package audit

import (
	"gorm.io/gorm"
	"time"
)

type Event struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	RequestID   string    `gorm:"index" json:"request_id"`
	Actor       string    `gorm:"index" json:"actor"`
	Action      string    `json:"action"`
	Target      string    `gorm:"index" json:"target"`
	Changes     string    `json:"changes,omitempty"`
	Replacement string    `json:"replacement,omitempty"`
	Namespaces  []string  `gorm:"serializer:json" json:"namespaces,omitempty"`
}

func (Event) TableName() string { return "audit_events" }

func Record(tx *gorm.DB, e Event) error {
	return tx.Create(&e).Error
}
