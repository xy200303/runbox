// Package auth authenticates bearer credentials separately from workspace identity.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

const (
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

var permissions = map[string][]string{
	Business: {Execute, Read, Write, DeleteWorkspace, Metrics},
	Admin:    {TokensRead, TokensWrite, AuditRead, Monitor, Policies, SettingsRead, Settings, StopTasks, NodesRead, NodesWrite, JoinReveal, JoinConfigure, JoinRotate},
}

type Grant struct {
	Purpose     string     `json:"purpose"`
	Permissions []string   `gorm:"serializer:json" json:"permissions"`
	Namespaces  []string   `gorm:"serializer:json" json:"namespaces,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type Token struct {
	Revocation *sandbox.RevocationStatus `gorm:"-" json:"revocation,omitempty"`
	ID         string                    `gorm:"primaryKey;size:40" json:"id"`
	Digest     string                    `gorm:"uniqueIndex;size:64;not null" json:"-"`
	Grant      `gorm:"embedded"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type Credential struct {
	Token
	Secret string `json:"token"`
}

func digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func issue(g Grant, value string) Credential {
	if value == "" {
		value = "rb_" + rand.Text() + rand.Text()
	}
	return Credential{Token: Token{ID: "tok_" + rand.Text(), Digest: digest(value), Grant: g, CreatedAt: time.Now().UTC()}, Secret: value}
}

func (g Grant) Allows(namespace string) bool {
	return len(g.Namespaces) == 0 || slices.Contains(g.Namespaces, namespace)
}

func (g Grant) Has(permission string) bool {
	return slices.Contains(g.Permissions, permission)
}

func (g Grant) covers(target Grant) bool {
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

func (g Grant) validate() error {
	allowed := permissions[g.Purpose]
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
	if g.ExpiresAt != nil && !g.ExpiresAt.After(time.Now()) {
		return sandbox.BadRequest("expires_at must be in the future")
	}
	return nil
}

func (t Token) Active(now time.Time) bool {
	return t.RevokedAt == nil && (t.ExpiresAt == nil || t.ExpiresAt.After(now))
}

// Administrative grants may be delegated only by an unrestricted administrator
// who holds every requested permission. Token managers may issue business grants.
func (t Token) mayManage(target Grant) bool {
	if t.Purpose != Admin || !t.Has(TokensWrite) || !t.covers(target) {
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
