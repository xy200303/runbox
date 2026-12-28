// Package model stores group mount configuration and audit history.
package model

import (
	"context"
	"encoding/json"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
	"gorm.io/gorm"
)

type row struct {
	Name   string `gorm:"primaryKey;size:128"`
	Config string `gorm:"type:text"`
}

func (row) TableName() string { return "group_shared_mounts" }

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&row{}); err != nil {
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Load(ctx context.Context) (map[string][]sandbox.Mount, error) {
	var rows []row
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string][]sandbox.Mount{}
	for _, r := range rows {
		var mounts []sandbox.Mount
		if err := json.Unmarshal([]byte(r.Config), &mounts); err != nil {
			return nil, err
		}
		out[r.Name] = mounts
	}
	return out, nil
}
func (s *Store) Save(ctx context.Context, actor, request, group, action, target string, mounts []sandbox.Mount) error {
	body, err := json.Marshal(mounts)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&row{Name: group, Config: string(body)}).Error; err != nil {
			return err
		}
		changes := ""
		if action == "mount.put" || action == "mount.delete" {
			changes = string(body)
		}
		return database.RecordAudit(tx, database.AuditRow{Actor: actor, RequestID: request, Group: group, Action: action, Target: target, Changes: changes})
	})
}
