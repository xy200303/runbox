// Package model implements GORM persistence for tokens and identity UID assignments.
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

type tokenRow struct {
	ID                string `gorm:"primaryKey;size:40"`
	IsMaster          bool   `gorm:"index"`
	Digest            string `gorm:"uniqueIndex;size:64;not null"`
	sandbox.SpaceSpec `gorm:"embedded"`
	Purpose           string   `gorm:"size:32"`
	Permissions       []string `gorm:"serializer:json"`
	Namespaces        []string `gorm:"serializer:json"`
	ExpiresAt         *time.Time
	CreatedAt         time.Time
	LastUsedAt        *time.Time
	RevokedAt         *time.Time
}

func (tokenRow) TableName() string { return "tokens" }

func toTokenRow(t contract.Token) tokenRow {
	return tokenRow{
		ID:          t.ID,
		IsMaster:    t.IsMaster,
		Digest:      t.Digest,
		SpaceSpec:   t.SpaceSpec,
		Purpose:     t.Purpose,
		Permissions: t.Permissions,
		Namespaces:  t.Namespaces,
		ExpiresAt:   t.ExpiresAt,
		CreatedAt:   t.CreatedAt,
		LastUsedAt:  t.LastUsedAt,
		RevokedAt:   t.RevokedAt,
	}
}

func fromTokenRow(r tokenRow) contract.Token {
	return contract.Token{
		ID:       r.ID,
		IsMaster: r.IsMaster,
		Digest:   r.Digest,
		Grant: contract.Grant{
			SpaceSpec:   r.SpaceSpec,
			Purpose:     r.Purpose,
			Permissions: r.Permissions,
			Namespaces:  r.Namespaces,
			ExpiresAt:   r.ExpiresAt,
		},
		CreatedAt:  r.CreatedAt,
		LastUsedAt: r.LastUsedAt,
		RevokedAt:  r.RevokedAt,
	}
}

type identityRow struct {
	Key          string    `gorm:"primaryKey;size:64"`
	Namespace    *string   `gorm:"size:128;index"`
	WorkspaceDir string    `gorm:"size:512"`
	UID          int64     `gorm:"uniqueIndex;not null"`
	CreatedAt    time.Time `gorm:"not null"`
	LastSeenAt   time.Time `gorm:"not null"`
}

func (identityRow) TableName() string { return "identities" }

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

func (s *Store) BootstrapAndLoad(ctx context.Context, masterCred *contract.Credential, masterRawDigest string, masterGrant contract.Grant) ([]contract.Token, error) {
	if err := s.db.WithContext(ctx).AutoMigrate(&tokenRow{}, &database.AuditRow{}); err != nil {
		return nil, err
	}
	var out []contract.Token
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if masterCred != nil && masterRawDigest != "" {
			var existingMaster tokenRow
			mErr := tx.Where("is_master = ? AND revoked_at IS NULL", true).First(&existingMaster).Error
			if errors.Is(mErr, gorm.ErrRecordNotFound) {
				var sameDigest tokenRow
				if tx.Where("digest = ? AND revoked_at IS NULL", masterRawDigest).First(&sameDigest).Error == nil {
					t := fromTokenRow(sameDigest)
					t.IsMaster = true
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
			} else if existingMaster.Digest != masterRawDigest {
				t := fromTokenRow(existingMaster)
				t.Digest = masterRawDigest
				t.Grant = masterGrant
				row := toTokenRow(t)
				if err := tx.Save(&row).Error; err != nil {
					return fmt.Errorf("sync master token from env: %w", err)
				}
			}
		}
		var rows []tokenRow
		if err := tx.Where("revoked_at IS NULL").Find(&rows).Error; err != nil {
			return err
		}
		out = make([]contract.Token, 0, len(rows))
		for _, r := range rows {
			out = append(out, fromTokenRow(r))
		}
		return nil
	})
	return out, err
}

func (s *Store) FlushLastUsed(pending map[string]time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		for id, at := range pending {
			if err := tx.Model(&tokenRow{}).Where("id = ?", id).Update("last_used_at", at).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListAll(ctx context.Context) ([]contract.Token, error) {
	var rows []tokenRow
	if err := s.db.WithContext(ctx).Order("is_master DESC, created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]contract.Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromTokenRow(r))
	}
	return out, nil
}

func (s *Store) ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error) {
	var ids []string
	err := s.db.WithContext(ctx).Model(&tokenRow{}).Where("revoked_at > ?", since).Order("id").Pluck("id", &ids).Error
	return ids, err
}

func (s *Store) IsTokenActive(ctx context.Context, tokenID string) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&tokenRow{}).Where("id = ? AND revoked_at IS NULL", tokenID).Count(&count).Error; err != nil {
		return false, err
	}
	return count == 1, nil
}

func (s *Store) UpdateSpace(ctx context.Context, liveActor contract.Token, requestID, idOrName string, patch sandbox.SpacePatch) (contract.Token, error) {
	var updated contract.Token
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r tokenRow
		err := tx.Where("(id = ? OR name = ?) AND revoked_at IS NULL", idOrName, idOrName).First(&r).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return sandbox.NotFound("space token not found")
		}
		if err != nil {
			return err
		}
		row := fromTokenRow(r)
		if row.IsMaster {
			return sandbox.BadRequest("master token settings are managed via runboxd.env")
		}
		if !liveActor.MayManage(row.Grant) {
			return sandbox.Forbidden("cannot manage this space token")
		}
		if patch.WorkspaceDir != nil {
			row.WorkspaceDir = *patch.WorkspaceDir
		}
		if patch.Isolated != nil {
			row.Isolated = *patch.Isolated
		}
		if patch.Isolation != nil {
			row.Isolation = *patch.Isolation
		}
		if patch.Image != nil {
			row.Image = *patch.Image
		}
		if patch.CPUs != nil {
			row.CPUs = *patch.CPUs
		}
		if patch.MemoryMB != nil {
			row.MemoryMB = *patch.MemoryMB
		}
		if patch.PIDs != nil {
			row.PIDs = *patch.PIDs
		}
		if patch.NetworkNone != nil {
			row.NetworkNone = *patch.NetworkNone
		}
		if patch.Runtime != nil {
			row.Runtime = *patch.Runtime
		}
		if patch.IdleTTLSeconds != nil {
			row.IdleTTLSeconds = *patch.IdleTTLSeconds
		}
		if patch.DefaultTimeoutSeconds != nil {
			row.DefaultTimeoutSeconds = *patch.DefaultTimeoutSeconds
		}
		if patch.MaxUploadBytes != nil {
			row.MaxUploadBytes = *patch.MaxUploadBytes
		}
		if patch.RetentionSeconds != nil {
			row.RetentionSeconds = *patch.RetentionSeconds
		}
		if err := row.Grant.NormalizeAndValidate(false, false); err != nil {
			return err
		}
		dbRow := toTokenRow(row)
		if err := tx.Save(&dbRow).Error; err != nil {
			return err
		}
		updated = row
		return database.RecordAudit(tx, database.AuditRow{
			Actor:      liveActor.ID,
			RequestID:  requestID,
			Action:     "token.update",
			Target:     row.ID,
			Namespaces: row.Namespaces,
		})
	})
	return updated, err
}

func (s *Store) ChangeToken(
	ctx context.Context,
	actor contract.Token,
	requestID, action, idOrName string,
	g contract.Grant,
	issueFn func(contract.Grant, bool) contract.Credential,
) (contract.Token, contract.Credential, error) {
	now := time.Now().UTC()
	var old contract.Token
	var next contract.Credential
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if action == "token.create" && g.Name != "" {
			var dup int64
			if err := tx.Model(&tokenRow{}).Where("name = ? AND revoked_at IS NULL", g.Name).Count(&dup).Error; err != nil {
				return err
			}
			if dup > 0 {
				return sandbox.Conflict("space_exists", fmt.Sprintf("space %q already has an active token; share, update or rotate it", g.Name))
			}
		}
		if action != "token.create" {
			var r tokenRow
			err := tx.Where("(id = ? OR name = ?) AND revoked_at IS NULL", idOrName, idOrName).First(&r).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sandbox.NotFound("token not found")
			}
			if err != nil {
				return err
			}
			old = fromTokenRow(r)
			if old.IsMaster && action == "token.revoke" {
				return sandbox.BadRequest("cannot revoke master token; update RUNBOX_TOKEN in runboxd.env instead")
			}
			_ = old.Grant.NormalizeAndValidate(old.IsMaster, false)
			g = old.Grant
			if !actor.IsMaster && !actor.Covers(g) {
				return sandbox.NotFound("token not found")
			}
			if action == "token.rotate" && !old.Active(now) {
				return sandbox.BadRequest("cannot rotate an expired token")
			}
		}
		if !actor.MayManage(g) {
			return sandbox.Forbidden("cannot manage this grant")
		}
		e := database.AuditRow{Actor: actor.ID, RequestID: requestID, Action: action, Target: old.ID, Namespaces: g.Namespaces}
		if old.ID != "" {
			q := tx.Model(&tokenRow{}).Where("id = ? AND revoked_at IS NULL", old.ID).Update("revoked_at", now)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected != 1 {
				return sandbox.NotFound("token not found")
			}
		}
		if action != "token.revoke" {
			next = issueFn(g, old.IsMaster)
			dbRow := toTokenRow(next.Token)
			if err := tx.Create(&dbRow).Error; err != nil {
				return err
			}
			if old.ID == "" {
				e.Target = next.ID
			} else {
				e.Replacement = next.ID
			}
		}
		return database.RecordAudit(tx, e)
	})
	return old, next, err
}

// IdentityStore implementation

func toIdentityRecord(r identityRow) contract.IdentityRecord {
	return contract.IdentityRecord{
		Key:          r.Key,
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

func (s *Store) visibleIdentities(ctx context.Context, scope []string) *gorm.DB {
	q := s.db.WithContext(ctx).Model(&identityRow{})
	switch {
	case scope == nil:
		return q
	case len(scope) == 1 && scope[0] == "":
		return q.Where("namespace IS NULL")
	default:
		return q.Where("namespace IN ?", scope)
	}
}

func (s *Store) NamespaceCounts(ctx context.Context, scope []string) ([]contract.NamespaceCount, error) {
	var rows []contract.NamespaceCount
	err := s.visibleIdentities(ctx, scope).Select("namespace, COUNT(*) AS total").Group("namespace").Scan(&rows).Error
	return rows, err
}

func (s *Store) IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]contract.IdentityRecord, error) {
	var rows []identityRow
	q := s.visibleIdentities(ctx, scope)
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
