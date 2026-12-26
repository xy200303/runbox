package database

import (
	"time"

	"gorm.io/gorm"
)

// AuditRow persists management activity in the transaction that changed state.
type AuditRow struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	RequestID   string    `gorm:"index" json:"request_id"`
	Actor       string    `gorm:"index" json:"actor"`
	Action      string    `json:"action"`
	Target      string    `gorm:"index" json:"target"`
	Group       string    `gorm:"size:128;index" json:"group,omitempty"`
	Changes     string    `json:"changes,omitempty"`
	Replacement string    `json:"replacement,omitempty"`
	Namespaces  []string  `gorm:"serializer:json" json:"namespaces,omitempty"`
}

func (AuditRow) TableName() string { return "audit_events" }

func RecordAudit(tx *gorm.DB, e AuditRow) error {
	return tx.Create(&e).Error
}
