// Package model implements GORM persistence for groups, tokens, Casbin rules, and identity UID assignments.
package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/auth/service"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type groupRow struct {
	Name                  string `gorm:"primaryKey;size:128"`
	Description           string `gorm:"size:256"`
	WorkspaceDir          string `gorm:"size:512"`
	Isolated              bool
	Isolation             string `gorm:"size:32"`
	Image                 string `gorm:"size:256"`
	CPUs                  float64
	MemoryMB              int64
	PIDs                  int64
	NetworkNone           bool
	NetworkMode           string `gorm:"size:32"`
	Runtime               string `gorm:"size:32"`
	IdleTTLSeconds        int
	DefaultTimeoutSeconds int
	MaxUploadBytes        int64
	RetentionSeconds      int64
	BuiltIn               bool
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

func (groupRow) TableName() string { return "groups" }

func toGroupRow(g sandbox.GroupInfo) groupRow {
	return groupRow{
		Name:                  g.Name,
		Description:           g.Description,
		WorkspaceDir:          g.WorkspaceDir,
		Isolated:              g.Isolated,
		Isolation:             g.Isolation,
		Image:                 g.Image,
		CPUs:                  g.CPUs,
		MemoryMB:              g.MemoryMB,
		PIDs:                  g.PIDs,
		NetworkNone:           g.NetworkNone,
		NetworkMode:           g.NetworkMode,
		Runtime:               g.Runtime,
		IdleTTLSeconds:        g.IdleTTLSeconds,
		DefaultTimeoutSeconds: g.DefaultTimeoutSeconds,
		MaxUploadBytes:        g.MaxUploadBytes,
		RetentionSeconds:      g.RetentionSeconds,
		BuiltIn:               g.BuiltIn || g.Name == contract.DefaultGroup,
		CreatedAt:             g.CreatedAt,
		UpdatedAt:             g.UpdatedAt,
	}
}

func fromGroupRow(r groupRow) sandbox.GroupInfo {
	sp := sandbox.GroupSpec{
		Name:                  r.Name,
		Description:           r.Description,
		WorkspaceDir:          r.WorkspaceDir,
		Isolated:              r.Isolated,
		Isolation:             r.Isolation,
		Image:                 r.Image,
		CPUs:                  r.CPUs,
		MemoryMB:              r.MemoryMB,
		PIDs:                  r.PIDs,
		NetworkNone:           r.NetworkNone,
		NetworkMode:           r.NetworkMode,
		Runtime:               r.Runtime,
		IdleTTLSeconds:        r.IdleTTLSeconds,
		DefaultTimeoutSeconds: r.DefaultTimeoutSeconds,
		MaxUploadBytes:        r.MaxUploadBytes,
		RetentionSeconds:      r.RetentionSeconds,
	}
	_ = contract.NormalizeGroupNetwork(&sp)
	if sp.NetworkMode == "" {
		sp.NetworkMode = sandbox.GroupNetworkPublicOnly
	}
	return sandbox.GroupInfo{
		GroupSpec: sp,
		BuiltIn:   r.BuiltIn || r.Name == contract.DefaultGroup,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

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

type identityRow struct {
	Key          string    `gorm:"primaryKey;size:64"`
	Group        string    `gorm:"size:128;index;default:'default'"`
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

func (s *Store) ListGroups(ctx context.Context) ([]sandbox.GroupInfo, error) {
	var rows []groupRow
	if err := s.db.WithContext(ctx).Order("built_in DESC, name ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]sandbox.GroupInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromGroupRow(r))
	}
	return out, nil
}

func (s *Store) CreateGroup(ctx context.Context, actorID, requestID string, spec sandbox.GroupSpec) (sandbox.GroupInfo, error) {
	if err := contract.ValidateGroupSpec(&spec, false); err != nil {
		return sandbox.GroupInfo{}, err
	}
	now := time.Now().UTC()
	var created sandbox.GroupInfo
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dup int64
		if err := tx.Model(&groupRow{}).Where("name = ?", spec.Name).Count(&dup).Error; err != nil {
			return err
		}
		if dup > 0 {
			return sandbox.Conflict("group_exists", fmt.Sprintf("group %q already exists", spec.Name))
		}
		info := sandbox.GroupInfo{
			GroupSpec: spec,
			CreatedAt: now,
			UpdatedAt: now,
		}
		row := toGroupRow(info)
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		created = fromGroupRow(row)
		changes, _ := json.Marshal(spec)
		return database.RecordAudit(tx, database.AuditRow{
			Actor:     actorID,
			RequestID: requestID,
			Action:    "group.create",
			Target:    spec.Name,
			Group:     spec.Name,
			Changes:   string(changes),
		})
	})
	return created, err
}

func applySpacePatch(sp *sandbox.GroupSpec, patch sandbox.GroupPatch) {
	if patch.Description != nil {
		sp.Description = *patch.Description
	}
	if patch.WorkspaceDir != nil {
		sp.WorkspaceDir = *patch.WorkspaceDir
	}
	if patch.Isolated != nil {
		sp.Isolated = *patch.Isolated
	}
	if patch.Isolation != nil {
		sp.Isolation = *patch.Isolation
	}
	if patch.Image != nil {
		sp.Image = *patch.Image
	}
	if patch.CPUs != nil {
		sp.CPUs = *patch.CPUs
	}
	if patch.MemoryMB != nil {
		sp.MemoryMB = *patch.MemoryMB
	}
	if patch.PIDs != nil {
		sp.PIDs = *patch.PIDs
	}
	if patch.NetworkMode != nil {
		sp.NetworkMode = *patch.NetworkMode
	} else if patch.NetworkNone != nil {
		sp.NetworkNone = *patch.NetworkNone
		if *patch.NetworkNone {
			sp.NetworkMode = sandbox.GroupNetworkNone
		} else if sp.NetworkMode == sandbox.GroupNetworkNone {
			sp.NetworkMode = sandbox.GroupNetworkPublicOnly
		}
	}
	if patch.Runtime != nil {
		sp.Runtime = *patch.Runtime
	}
	if patch.IdleTTLSeconds != nil {
		sp.IdleTTLSeconds = *patch.IdleTTLSeconds
	}
	if patch.DefaultTimeoutSeconds != nil {
		sp.DefaultTimeoutSeconds = *patch.DefaultTimeoutSeconds
	}
	if patch.MaxUploadBytes != nil {
		sp.MaxUploadBytes = *patch.MaxUploadBytes
	}
	if patch.RetentionSeconds != nil {
		sp.RetentionSeconds = *patch.RetentionSeconds
	}
}

func (s *Store) UpdateGroup(ctx context.Context, actorID, requestID, name string, patch sandbox.GroupPatch) (sandbox.GroupInfo, error) {
	name = strings.TrimSpace(name)
	var updated sandbox.GroupInfo
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r groupRow
		err := tx.Where("name = ?", name).First(&r).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return contract.GroupNotFoundError(name)
		}
		if err != nil {
			return err
		}
		info := fromGroupRow(r)
		if info.Name == contract.DefaultGroup && patch.WorkspaceDir != nil && strings.TrimSpace(*patch.WorkspaceDir) != "" {
			return sandbox.BadRequest("default group workspace_dir is managed by RUNBOX_ROOT")
		}
		applySpacePatch(&info.GroupSpec, patch)
		if err := contract.ValidateGroupSpec(&info.GroupSpec, info.Name == contract.DefaultGroup); err != nil {
			return err
		}
		info.UpdatedAt = time.Now().UTC()
		dbRow := toGroupRow(info)
		if err := tx.Save(&dbRow).Error; err != nil {
			return err
		}

		// Keep embedded SpaceSpec on single-group tokens in sync for legacy readers.
		var tokRows []tokenRow
		if err := tx.Where("name = ? AND revoked_at IS NULL", name).Find(&tokRows).Error; err == nil {
			for _, tr := range tokRows {
				tr.SpaceSpec = info.GroupSpec
				_ = tx.Save(&tr).Error
			}
		}

		updated = info
		changes, _ := json.Marshal(patch)
		return database.RecordAudit(tx, database.AuditRow{
			Actor:     actorID,
			RequestID: requestID,
			Action:    "group.update",
			Target:    name,
			Group:     name,
			Changes:   string(changes),
		})
	})
	return updated, err
}

func (s *Store) DeleteGroup(ctx context.Context, actorID, requestID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == contract.DefaultGroup {
		return sandbox.BadRequest("cannot delete built-in default group")
	}
	now := time.Now().UTC()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r groupRow
		err := tx.Where("name = ?", name).First(&r).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return contract.GroupNotFoundError(name)
		}
		if err != nil {
			return err
		}
		var activeIdentities int64
		if err := tx.Model(&identityRow{}).Where(`"group" = ?`, name).Count(&activeIdentities).Error; err != nil {
			return err
		}
		if activeIdentities > 0 {
			return sandbox.Conflict("group_not_empty", fmt.Sprintf("group %q still has %d workspace(s); delete workspaces first", name, activeIdentities))
		}
		// Revoke single-group tokens bound exclusively to this group, and strip this group from multi-group tokens.
		var activeToks []tokenRow
		if err := tx.Where("revoked_at IS NULL OR (grace_until IS NOT NULL AND grace_until > ?)", now).Find(&activeToks).Error; err != nil {
			return err
		}
		for _, tr := range activeToks {
			if tr.IsMaster {
				continue
			}
			tok := fromTokenRow(tr)
			grps := tok.EffectiveGroups()
			if !slices.Contains(grps, name) {
				continue
			}
			remaining := slices.DeleteFunc(slices.Clone(grps), func(g string) bool { return g == name })
			if len(remaining) == 0 {
				if err := tx.Model(&tokenRow{}).Where("id = ?", tr.ID).Updates(map[string]any{
					"revoked_at":  now,
					"grace_until": nil,
				}).Error; err != nil {
					return err
				}
			} else {
				tr.Groups = remaining
				if tr.Name == name {
					tr.Name = remaining[0]
				}
				if err := tx.Save(&tr).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Delete(&groupRow{}, "name = ?", name).Error; err != nil {
			return err
		}
		return database.RecordAudit(tx, database.AuditRow{
			Actor:     actorID,
			RequestID: requestID,
			Action:    "group.delete",
			Target:    name,
			Group:     name,
		})
	})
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

func normalizeRecordGroup(g string) string {
	if g == "" {
		return contract.DefaultGroup
	}
	return g
}

func toIdentityRecord(r identityRow) contract.IdentityRecord {
	return contract.IdentityRecord{
		Key:          r.Key,
		Group:        normalizeRecordGroup(r.Group),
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
		Group:        normalizeRecordGroup(rec.Group),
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

func (s *Store) visibleIdentities(ctx context.Context, groups []string, namespaces []string) *gorm.DB {
	q := s.db.WithContext(ctx).Model(&identityRow{})
	if groups != nil {
		if slices.Contains(groups, contract.DefaultGroup) {
			q = q.Where(`("group" IN ? OR "group" = '' OR "group" IS NULL)`, groups)
		} else {
			q = q.Where(`"group" IN ?`, groups)
		}
	}
	switch {
	case namespaces == nil:
		return q
	case len(namespaces) == 1 && namespaces[0] == "":
		return q.Where("namespace IS NULL")
	default:
		return q.Where("namespace IN ?", namespaces)
	}
}

func (s *Store) NamespaceCounts(ctx context.Context, scope []string) ([]contract.NamespaceCount, error) {
	return s.NamespaceCountsScoped(ctx, nil, scope)
}

func (s *Store) NamespaceCountsScoped(ctx context.Context, groups []string, namespaces []string) ([]contract.NamespaceCount, error) {
	var rows []contract.NamespaceCount
	err := s.visibleIdentities(ctx, groups, namespaces).
		Select(`COALESCE(NULLIF("group", ''), 'default') AS "group", namespace, COUNT(*) AS total`).
		Group(`COALESCE(NULLIF("group", ''), 'default'), namespace`).
		Scan(&rows).Error
	return rows, err
}

func (s *Store) IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]contract.IdentityRecord, error) {
	return s.IdentityPageScoped(ctx, nil, scope, after, limit)
}

func (s *Store) IdentityPageScoped(ctx context.Context, groups []string, namespaces []string, after string, limit int) ([]contract.IdentityRecord, error) {
	var rows []identityRow
	q := s.visibleIdentities(ctx, groups, namespaces)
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

func (s *Store) GroupCounts(ctx context.Context) (map[string]int, error) {
	var rows []struct {
		Group string
		Total int
	}
	err := s.db.WithContext(ctx).Model(&identityRow{}).
		Select(`COALESCE(NULLIF("group", ''), 'default') AS "group", COUNT(*) AS total`).
		Group(`COALESCE(NULLIF("group", ''), 'default')`).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[normalizeRecordGroup(r.Group)] = r.Total
	}
	return out, nil
}
