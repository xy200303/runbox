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
