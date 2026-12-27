// Package model implements GORM persistence for groups, tokens, Casbin rules, and identity UID assignments.
package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/auth/service"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Store struct {
	dbStore *database.Store
	db      *gorm.DB
}

var (
	_ service.TokenStore    = (*Store)(nil)
	_ service.IdentityStore = (*Store)(nil)
)

func New(dbStore *database.Store) (*Store, error) {
	db := dbStore.DB()
	if err := db.AutoMigrate(&identityRow{}, &database.AuditRow{}); err != nil {
		return nil, err
	}
	return &Store{dbStore: dbStore, db: db}, nil
}

func NewWithDB(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&identityRow{}, &database.AuditRow{}); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s.dbStore != nil {
		return s.dbStore.Close()
	}
	return nil
}

func (s *Store) HasTokensTable(ctx context.Context) bool {
	return s.db.WithContext(ctx).Migrator().HasTable(&tokenRow{})
}

func (s *Store) BootstrapAndLoad(
	ctx context.Context,
	masterCred *contract.Credential,
	masterRawDigest string,
	masterGrant contract.Grant,
) ([]contract.Token, []sandbox.GroupInfo, error) {
	if err := s.db.WithContext(ctx).AutoMigrate(&groupRow{}, &tokenRow{}, &database.AuditRow{}); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	var outTokens []contract.Token
	var outGroups []sandbox.GroupInfo

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Ensure built-in default group always exists.
		var defGrp groupRow
		if errors.Is(tx.Where("name = ?", contract.DefaultGroup).First(&defGrp).Error, gorm.ErrRecordNotFound) {
			defGrp = toGroupRow(sandbox.GroupInfo{
				GroupSpec: sandbox.GroupSpec{
					Name:        contract.DefaultGroup,
					Description: "默认业务分组",
					NetworkMode: sandbox.GroupNetworkPublicOnly,
				},
				BuiltIn:   true,
				CreatedAt: now,
				UpdatedAt: now,
			})
			if err := tx.Create(&defGrp).Error; err != nil {
				return fmt.Errorf("seed default group: %w", err)
			}
		}

		if masterCred != nil && masterRawDigest != "" {
			var existingMaster tokenRow
			mErr := tx.Where("is_master = ? AND revoked_at IS NULL", true).First(&existingMaster).Error
			if errors.Is(mErr, gorm.ErrRecordNotFound) {
				var sameDigest tokenRow
				if tx.Where("digest = ? AND revoked_at IS NULL", masterRawDigest).First(&sameDigest).Error == nil {
					t := fromTokenRow(sameDigest)
					t.IsMaster = true
					t.TokenPreview = masterCred.TokenPreview
					t.Grant = masterGrant
					row := toTokenRow(t)
					if err := tx.Save(&row).Error; err != nil {
						return err
					}
				} else {
					row := toTokenRow(masterCred.Token)
					if err := tx.Create(&row).Error; err != nil {
						return fmt.Errorf("initialize master token: %w", err)
					}
					if err := database.RecordAudit(tx, database.AuditRow{Actor: "local", Action: "token.bootstrap", Target: masterCred.ID}); err != nil {
						return err
					}
				}
			} else if mErr != nil {
				return mErr
			} else if existingMaster.Digest != masterRawDigest || existingMaster.Role != sandbox.RoleSuperadmin || existingMaster.TokenPreview != masterCred.TokenPreview {
				t := fromTokenRow(existingMaster)
				t.Digest = masterRawDigest
				t.TokenPreview = masterCred.TokenPreview
				t.Grant = masterGrant
				row := toTokenRow(t)
				if err := tx.Save(&row).Error; err != nil {
					return fmt.Errorf("sync master token from env: %w", err)
				}
			}
		}

		var rows []tokenRow
		if err := tx.Where("revoked_at IS NULL OR (grace_until IS NOT NULL AND grace_until > ?)", now).Find(&rows).Error; err != nil {
			return err
		}

		// Auto-migrate legacy v0.6 space tokens into persistent groups rows without losing settings.
		for i := range rows {
			r := &rows[i]
			if !r.IsMaster && r.Name != "" && r.Name != contract.DefaultGroup {
				var existingGrp groupRow
				if errors.Is(tx.Where("name = ?", r.Name).First(&existingGrp).Error, gorm.ErrRecordNotFound) {
					sp := r.SpaceSpec
					_ = contract.NormalizeGroupNetwork(&sp)
					if sp.NetworkMode == "" {
						sp.NetworkMode = sandbox.GroupNetworkPublicOnly
					}
					gRow := toGroupRow(sandbox.GroupInfo{
						GroupSpec: sp,
						CreatedAt: r.CreatedAt,
						UpdatedAt: now,
					})
					if err := tx.Create(&gRow).Error; err != nil {
						return err
					}
				}
				if r.Role == "" {
					r.Role = sandbox.RoleGroupRunner
					r.Groups = []string{r.Name}
					_ = tx.Save(r).Error
				}
			}
			outTokens = append(outTokens, fromTokenRow(*r))
		}

		var gRows []groupRow
		if err := tx.Order("built_in DESC, name ASC").Find(&gRows).Error; err != nil {
			return err
		}
		outGroups = make([]sandbox.GroupInfo, 0, len(gRows))
		for _, gr := range gRows {
			outGroups = append(outGroups, fromGroupRow(gr))
		}
		return nil
	})
	return outTokens, outGroups, err
}
