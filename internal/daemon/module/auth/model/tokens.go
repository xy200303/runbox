package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type tokenRow struct {
	ID                string   `gorm:"primaryKey;size:40"`
	IsMaster          bool     `gorm:"index"`
	Digest            string   `gorm:"uniqueIndex;size:64;not null"`
	TokenPreview      string   `gorm:"size:48"`
	Label             string   `gorm:"size:128"`
	Role              string   `gorm:"size:32;index"`
	Groups            []string `gorm:"serializer:json"`
	sandbox.SpaceSpec `gorm:"embedded"`
	Purpose           string   `gorm:"size:32"`
	Permissions       []string `gorm:"serializer:json"`
	Namespaces        []string `gorm:"serializer:json"`
	ExpiresAt         *time.Time
	GraceUntil        *time.Time `gorm:"index"`
	ReplacedBy        string     `gorm:"size:40"`
	CreatedAt         time.Time
	LastUsedAt        *time.Time
	RevokedAt         *time.Time
}

func (tokenRow) TableName() string { return "tokens" }

func toTokenRow(t contract.Token) tokenRow {
	return tokenRow{
		ID:           t.ID,
		IsMaster:     t.IsMaster,
		Digest:       t.Digest,
		TokenPreview: t.TokenPreview,
		Label:        t.Label,
		Role:         t.Role,
		Groups:       t.Groups,
		SpaceSpec:    t.SpaceSpec,
		Purpose:      t.Purpose,
		Permissions:  t.Permissions,
		Namespaces:   t.Namespaces,
		ExpiresAt:    t.ExpiresAt,
		GraceUntil:   t.GraceUntil,
		ReplacedBy:   t.ReplacedBy,
		CreatedAt:    t.CreatedAt,
		LastUsedAt:   t.LastUsedAt,
		RevokedAt:    t.RevokedAt,
	}
}

func fallbackPreview(r tokenRow) string {
	if r.TokenPreview != "" {
		return r.TokenPreview
	}
	if strings.HasPrefix(r.ID, "tok_") && len(r.ID) == 12 {
		return "rb_" + strings.TrimPrefix(r.ID, "tok_")
	}
	suffix := r.ID
	if len(suffix) > 6 {
		suffix = suffix[len(suffix)-6:]
	}
	return "rb_" + suffix
}

func fromTokenRow(r tokenRow) contract.Token {
	return contract.Token{
		ID:           r.ID,
		IsMaster:     r.IsMaster,
		TokenPreview: fallbackPreview(r),
		GraceUntil:   r.GraceUntil,
		ReplacedBy:   r.ReplacedBy,
		Digest:       r.Digest,
		Grant: contract.Grant{
			SpaceSpec:   r.SpaceSpec,
			Label:       r.Label,
			Role:        r.Role,
			Groups:      r.Groups,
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
	now := time.Now().UTC()
	var ids []string
	err := s.db.WithContext(ctx).Model(&tokenRow{}).
		Where("revoked_at > ? AND (grace_until IS NULL OR grace_until <= ?)", since, now).
		Order("id").
		Pluck("id", &ids).Error
	return ids, err
}

func (s *Store) IsTokenActive(ctx context.Context, tokenID string) (bool, error) {
	now := time.Now().UTC()
	var count int64
	if err := s.db.WithContext(ctx).Model(&tokenRow{}).
		Where("id = ? AND (revoked_at IS NULL OR (grace_until IS NOT NULL AND grace_until > ?))", tokenID, now).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count == 1, nil
}

func hasSpacePatchFields(p sandbox.SpacePatch) bool {
	return p.Description != nil ||
		p.WorkspaceDir != nil ||
		p.Isolated != nil ||
		p.Isolation != nil ||
		p.Image != nil ||
		p.CPUs != nil ||
		p.MemoryMB != nil ||
		p.PIDs != nil ||
		p.NetworkNone != nil ||
		p.NetworkMode != nil ||
		p.Runtime != nil ||
		p.IdleTTLSeconds != nil ||
		p.DefaultTimeoutSeconds != nil ||
		p.MaxUploadBytes != nil ||
		p.RetentionSeconds != nil
}

func (s *Store) UpdateToken(
	ctx context.Context,
	liveActor contract.Token,
	requestID, idOrName string,
	patch sandbox.TokenPatch,
) (contract.Token, *sandbox.GroupInfo, error) {
	var updated contract.Token
	var updatedGroup *sandbox.GroupInfo
	now := time.Now().UTC()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r tokenRow
		err := tx.Where("(id = ? OR name = ?) AND revoked_at IS NULL", idOrName, idOrName).First(&r).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return sandbox.NotFound("token not found")
		}
		if err != nil {
			return err
		}
		row := fromTokenRow(r)
		if row.IsMaster {
			return sandbox.BadRequest("master token settings are managed via runboxd.env")
		}
		if !liveActor.MayManage(row.Grant) {
			return sandbox.Forbidden("cannot manage this token")
		}
		if patch.Label != nil {
			row.Label = *patch.Label
		}
		if patch.Role != nil {
			row.Role = *patch.Role
		}
		if patch.Groups != nil {
			row.Groups = *patch.Groups
			if len(row.Groups) == 1 && row.Groups[0] != contract.DomainWildcard {
				row.Name = row.Groups[0]
			} else {
				row.Name = ""
			}
		}
		if hasSpacePatchFields(patch.SpacePatch) {
			if !liveActor.IsSuperadmin() {
				return sandbox.Forbidden("group container settings require superadmin")
			}
			applySpacePatch(&row.SpaceSpec, patch.SpacePatch)
		}
		if err := row.Grant.NormalizeAndValidate(false, false); err != nil {
			return err
		}
		if !liveActor.MayManage(row.Grant) {
			return sandbox.Forbidden("cannot escalate token privileges")
		}
		for _, grp := range row.EffectiveGroups() {
			if grp == contract.DomainWildcard || contract.HasGlobMeta(grp) {
				continue
			}
			var gr groupRow
			if err := tx.Where("name = ?", grp).First(&gr).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return contract.GroupNotFoundError(grp)
				}
				return err
			}
			if hasSpacePatchFields(patch.SpacePatch) && row.Name == grp {
				gInfo := fromGroupRow(gr)
				applySpacePatch(&gInfo.GroupSpec, patch.SpacePatch)
				if err := contract.ValidateGroupSpec(&gInfo.GroupSpec, grp == contract.DefaultGroup); err != nil {
					return err
				}
				gInfo.UpdatedAt = now
				gDB := toGroupRow(gInfo)
				if err := tx.Save(&gDB).Error; err != nil {
					return err
				}
				updatedGroup = &gInfo
			}
		}
		dbRow := toTokenRow(row)
		if err := tx.Save(&dbRow).Error; err != nil {
			return err
		}
		updated = row
		changes, _ := json.Marshal(patch)
		var auditGroup string
		if grps := row.EffectiveGroups(); len(grps) == 1 && grps[0] != contract.DomainWildcard {
			auditGroup = grps[0]
		}
		return database.RecordAudit(tx, database.AuditRow{
			Actor:      liveActor.ID,
			RequestID:  requestID,
			Action:     "token.update",
			Target:     row.ID,
			Group:      auditGroup,
			Changes:    string(changes),
			Namespaces: row.Namespaces,
		})
	})
	return updated, updatedGroup, err
}

func (s *Store) ChangeToken(
	ctx context.Context,
	actor contract.Token,
	requestID, action, idOrName string,
	g contract.Grant,
	legacySpaceCreate bool,
	graceSeconds int,
	issueFn func(contract.Grant, bool) contract.Credential,
) (contract.Token, contract.Credential, *sandbox.GroupInfo, error) {
	now := time.Now().UTC()
	var old contract.Token
	var next contract.Credential
	var upsertedGroup *sandbox.GroupInfo

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if action == "token.create" {
			if legacySpaceCreate && g.Name != "" {
				if !actor.IsSuperadmin() {
					return sandbox.Forbidden("creating a group space requires superadmin")
				}
				var dup int64
				if err := tx.Model(&tokenRow{}).Where("name = ? AND revoked_at IS NULL", g.Name).Count(&dup).Error; err != nil {
					return err
				}
				if dup > 0 {
					return sandbox.Conflict("space_exists", fmt.Sprintf("space %q already has an active token; share, update or rotate it", g.Name))
				}
				// Auto-upsert corresponding group in groups table for legacy CreateSpaceToken callers.
				sp := g.SpaceSpec
				if err := contract.ValidateGroupSpec(&sp, false); err != nil {
					return err
				}
				var gr groupRow
				gErr := tx.Where("name = ?", sp.Name).First(&gr).Error
				if errors.Is(gErr, gorm.ErrRecordNotFound) {
					info := sandbox.GroupInfo{GroupSpec: sp, CreatedAt: now, UpdatedAt: now}
					gr = toGroupRow(info)
					if err := tx.Create(&gr).Error; err != nil {
						return err
					}
				} else if gErr == nil {
					info := fromGroupRow(gr)
					info.GroupSpec = sp
					info.UpdatedAt = now
					gr = toGroupRow(info)
					if err := tx.Save(&gr).Error; err != nil {
						return err
					}
				} else {
					return gErr
				}
				gInfo := fromGroupRow(gr)
				upsertedGroup = &gInfo
			} else {
				// Explicit group existence check: all concrete (non-wildcard) referenced groups must exist!
				for _, grp := range g.EffectiveGroups() {
					if grp == contract.DomainWildcard || contract.HasGlobMeta(grp) {
						continue
					}
					var gr groupRow
					if err := tx.Where("name = ?", grp).First(&gr).Error; err != nil {
						if errors.Is(err, gorm.ErrRecordNotFound) {
							return contract.GroupNotFoundError(grp)
						}
						return err
					}
					if len(g.EffectiveGroups()) == 1 && gr.Name != contract.DefaultGroup {
						info := fromGroupRow(gr)
						g.SpaceSpec = info.GroupSpec
					}
				}
			}
		}

		if action != "token.create" {
			var r tokenRow
			q := tx.Where("(id = ? OR name = ?)", idOrName, idOrName)
			if action == "token.revoke" {
				q = q.Where("revoked_at IS NULL OR (grace_until IS NOT NULL AND grace_until > ?)", now)
			} else {
				q = q.Where("revoked_at IS NULL")
			}
			err := q.Order("created_at DESC").First(&r).Error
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
			if !actor.IsSuperadmin() && !actor.Covers(g) {
				return sandbox.NotFound("token not found")
			}
			if action == "token.rotate" && !old.Active(now) {
				return sandbox.BadRequest("cannot rotate an expired token")
			}
		}
		if !actor.MayManage(g) {
			return sandbox.Forbidden("cannot manage this grant")
		}

		var auditGroup string
		if grps := g.EffectiveGroups(); len(grps) == 1 && grps[0] != contract.DomainWildcard {
			auditGroup = grps[0]
		}
		e := database.AuditRow{
			Actor:      actor.ID,
			RequestID:  requestID,
			Action:     action,
			Target:     old.ID,
			Group:      auditGroup,
			Namespaces: g.Namespaces,
		}

		if action != "token.revoke" {
			next = issueFn(g, old.IsMaster)
		}

		if old.ID != "" {
			updates := map[string]any{
				"revoked_at":  now,
				"grace_until": nil,
			}
			if action == "token.rotate" {
				updates["replaced_by"] = next.ID
				if graceSeconds > 0 {
					until := now.Add(time.Duration(graceSeconds) * time.Second)
					if old.ExpiresAt != nil && old.ExpiresAt.Before(until) {
						until = *old.ExpiresAt
					}
					updates["grace_until"] = until
					old.GraceUntil = &until
				}
			}
			old.RevokedAt = &now
			old.ReplacedBy = next.ID
			q := tx.Model(&tokenRow{}).Where("id = ?", old.ID).Updates(updates)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected != 1 {
				return sandbox.NotFound("token not found")
			}
			if action == "token.rotate" && graceSeconds > 0 {
				e.Changes = fmt.Sprintf(`{"grace_seconds":%d}`, graceSeconds)
			}
		}

		if action != "token.revoke" {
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
	return old, next, upsertedGroup, err
}

// IdentityStore implementation
