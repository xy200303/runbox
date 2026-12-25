// Package contract declares authentication, space token, and identity UID contracts.
package contract

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/shared/caller"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	Master          = "master"
	Business        = "business"
	Admin           = "admin"
	Execute         = "execute"
	Read            = "files.read"
	Write           = "files.write"
	DeleteWorkspace = "workspace.delete"
	Metrics         = "metrics.read"
	TokensRead      = "tokens.read"
	TokensWrite     = "tokens.write"
	AuditRead       = "audit.read"
	Monitor         = "monitor.read"
	Policies        = "policies.write"
	SettingsRead    = "settings.read"
	Settings        = "settings.write"
	StopTasks       = "tasks.stop"
	NodesRead       = "nodes.read"
	NodesWrite      = "nodes.write"
	JoinReveal      = "join.reveal"
	JoinConfigure   = "join.configure"
	JoinRotate      = "join.rotate"
)

var (
	ErrIdentityNotFound = errors.New("identity not found")
	SpacePermissions    = []string{Execute, Read, Write, DeleteWorkspace}
	RolePermissions     = map[string][]string{
		Business: {Execute, Read, Write, DeleteWorkspace, Metrics},
		Admin:    {TokensRead, TokensWrite, AuditRead, Monitor, Policies, SettingsRead, Settings, StopTasks, NodesRead, NodesWrite, JoinReveal, JoinConfigure, JoinRotate},
	}
)

func MasterPermissions() []string {
	out := make([]string, 0, len(RolePermissions[Business])+len(RolePermissions[Admin]))
	out = append(out, RolePermissions[Business]...)
	out = append(out, RolePermissions[Admin]...)
	return out
}

type Grant struct {
	sandbox.SpaceSpec
	Purpose     string     `json:"purpose,omitempty"`
	Permissions []string   `json:"permissions,omitempty"`
	Namespaces  []string   `json:"namespaces,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type Token struct {
	Revocation *sandbox.RevocationStatus `json:"revocation,omitempty"`
	ID         string                    `json:"id"`
	IsMaster   bool                      `json:"is_master,omitempty"`
	Digest     string                    `json:"-"`
	Grant
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type Credential struct {
	Token
	Secret string `json:"token"`
}

func (g Grant) Allows(namespace string) bool {
	return len(g.Namespaces) == 0 || slices.Contains(g.Namespaces, namespace)
}

func (g Grant) Has(permission string) bool {
	return slices.Contains(g.Permissions, permission)
}

func (g Grant) Covers(target Grant) bool {
	if len(g.Namespaces) == 0 {
		return true
	}
	if len(target.Namespaces) == 0 {
		return false
	}
	for _, ns := range target.Namespaces {
		if !g.Allows(ns) {
			return false
		}
	}
	return true
}

func ValidateSpaceSpec(sp *sandbox.SpaceSpec, allowDefault bool) error {
	sp.Name = strings.TrimSpace(sp.Name)
	if sp.Name != "" {
		if (!allowDefault && sp.Name == "default") || sp.Name == "admin" || !sandbox.ValidNamespace(sp.Name) {
			return sandbox.BadRequest("space name must be a valid identifier (cannot be 'default' or 'admin')")
		}
	}
	sp.WorkspaceDir = strings.TrimSpace(sp.WorkspaceDir)
	if sp.WorkspaceDir != "" {
		if strings.ContainsRune(sp.WorkspaceDir, 0) {
			return sandbox.BadRequest("invalid workspace_dir")
		}
		sp.WorkspaceDir = filepath.Clean(sp.WorkspaceDir)
	}
	sp.Isolation = strings.TrimSpace(sp.Isolation)
	if sp.Isolation != "" && !sandbox.ValidIsolation(sp.Isolation) {
		return sandbox.BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	sp.Image = strings.TrimSpace(sp.Image)
	if strings.ContainsAny(sp.Image, " \t\r\n") {
		return sandbox.BadRequest("image must not contain whitespace")
	}
	sp.Runtime = strings.TrimSpace(sp.Runtime)
	if sp.Runtime != "" && sp.Runtime != sandbox.RuntimeRunc && sp.Runtime != sandbox.RuntimeRunsc {
		return sandbox.BadRequest("runtime must be runc or runsc")
	}
	if sp.CPUs < 0 || sp.CPUs > 256 {
		return sandbox.BadRequest("cpus must be between 0 and 256")
	}
	if (sp.MemoryMB != 0 && sp.MemoryMB < 64) || sp.MemoryMB > 1<<20 {
		return sandbox.BadRequest("memory_mb must be 0 or >= 64")
	}
	if (sp.PIDs != 0 && sp.PIDs < 16) || sp.PIDs > 1<<20 {
		return sandbox.BadRequest("pids must be 0 or >= 16")
	}
	if sp.IdleTTLSeconds < 0 || sp.DefaultTimeoutSeconds < 0 || sp.MaxUploadBytes < 0 || sp.RetentionSeconds < 0 {
		return sandbox.BadRequest("space limits must not be negative")
	}
	return nil
}

func (g *Grant) NormalizeAndValidate(isMaster bool, checkExpiry bool) error {
	if isMaster {
		g.Name = "default"
		g.Purpose = Master
		g.Permissions = MasterPermissions()
		g.Namespaces = nil
		return ValidateSpaceSpec(&g.SpaceSpec, true)
	}
	if err := ValidateSpaceSpec(&g.SpaceSpec, false); err != nil {
		return err
	}
	if g.Name != "" {
		if g.Purpose == "" {
			g.Purpose = Business
		}
		if g.Purpose != Business {
			return sandbox.BadRequest("space tokens must have business purpose")
		}
		if len(g.Permissions) == 0 {
			g.Permissions = slices.Clone(SpacePermissions)
		}
		if len(g.Namespaces) == 0 {
			g.Namespaces = []string{g.Name}
		} else if len(g.Namespaces) != 1 || g.Namespaces[0] != g.Name {
			return sandbox.BadRequest("space token namespaces must match space name")
		}
	}
	if g.Purpose == Master {
		return sandbox.BadRequest("master tokens can only be configured via RUNBOX_TOKEN")
	}
	allowed := RolePermissions[g.Purpose]
	if len(g.Permissions) == 0 || len(g.Permissions) > len(allowed) || len(g.Namespaces) > 256 {
		return sandbox.BadRequest("invalid purpose, permissions or namespaces")
	}
	for i, p := range g.Permissions {
		if !slices.Contains(allowed, p) || slices.Contains(g.Permissions[:i], p) {
			return sandbox.BadRequest("invalid or duplicate permission")
		}
		if len(g.Namespaces) > 0 {
			switch p {
			case Metrics, SettingsRead, Settings, NodesRead, NodesWrite, JoinReveal, JoinConfigure, JoinRotate:
				return sandbox.BadRequest("global permission requires an unrestricted namespace scope")
			}
		}
	}
	for i, ns := range g.Namespaces {
		if !sandbox.ValidNamespace(ns) || slices.Contains(g.Namespaces[:i], ns) {
			return sandbox.BadRequest("invalid or duplicate namespace")
		}
	}
	if checkExpiry && g.ExpiresAt != nil && !g.ExpiresAt.After(time.Now()) {
		return sandbox.BadRequest("expires_at must be in the future")
	}
	return nil
}

func (t Token) Active(now time.Time) bool {
	return t.RevokedAt == nil && (t.ExpiresAt == nil || t.ExpiresAt.After(now))
}

func (t Token) CanAccess(purpose string) bool {
	return t.IsMaster || t.Purpose == Master || t.Purpose == purpose
}

func (t Token) Has(permission string) bool {
	if permission == "" || t.IsMaster || t.Purpose == Master {
		return true
	}
	return slices.Contains(t.Permissions, permission)
}

func (t Token) Allows(namespace string) bool {
	if t.IsMaster || t.Purpose == Master || len(t.Namespaces) == 0 {
		return true
	}
	return slices.Contains(t.Namespaces, namespace)
}

func (t Token) Covers(target Grant) bool {
	if t.IsMaster || t.Purpose == Master {
		return true
	}
	return t.Grant.Covers(target)
}

func (t Token) MayManage(target Grant) bool {
	if t.IsMaster || t.Purpose == Master {
		return true
	}
	if !t.CanAccess(Admin) || !t.Has(TokensWrite) || !t.Covers(target) {
		return false
	}
	if t.ExpiresAt != nil && (target.ExpiresAt == nil || target.ExpiresAt.After(*t.ExpiresAt)) {
		return false
	}
	if target.Purpose == Admin {
		if len(t.Namespaces) > 0 {
			return false
		}
		for _, p := range target.Permissions {
			if !t.Has(p) {
				return false
			}
		}
	}
	return true
}

func (t Token) ToPermissions() caller.Permissions {
	return caller.Permissions{
		ID:          t.ID,
		Name:        t.Name,
		IsMaster:    t.IsMaster || t.Purpose == Master,
		Permissions: t.Permissions,
		Namespaces:  t.Namespaces,
		SpaceSpec:   t.SpaceSpec,
	}
}

type IdentityRecord struct {
	Key          string
	Namespace    *string
	WorkspaceDir string
	UID          int64
	CreatedAt    time.Time
	LastSeenAt   time.Time
}

type NamespaceCount struct {
	Namespace *string
	Total     int
}

type Authenticator interface {
	Authenticate(raw, purpose string) (Token, error)
	Resume(rawDigest, purpose string) (Token, error)
	LookupSpace(name string) (sandbox.SpaceSpec, bool)
	ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error)
	IsTokenActive(ctx context.Context, tokenID string) (bool, error)
}

type IdentityDirectory interface {
	AllIdentities() ([]IdentityRecord, error)
	Assign(c caller.Caller) (int, error)
	Release(key string, reap func(int) error) error
	Lookup(key string) (int, bool)
	LookupDir(key string) string
	LookupNamespace(key string) string
	CustomWorkspaces() map[string]int
	Touch(key string)
	LastSeen(key string) time.Time
	IdleBefore(cutoff time.Time) []string
	GetIdentity(ctx context.Context, key string) (IdentityRecord, error)
	NamespaceCounts(ctx context.Context, scope []string) ([]NamespaceCount, error)
	IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]IdentityRecord, error)
	HasTokensTable(ctx context.Context) bool
}
