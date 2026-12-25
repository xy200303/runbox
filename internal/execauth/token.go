// Package execauth signs and verifies short-lived Ed25519 credentials used
// between a host runboxd daemon and container runbox-exec instances.
package execauth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/sdk/go"
)

const (
	Purpose        = "container_exec"
	ControlPurpose = "container_control"
)

// Claims binds one request to a target container, workspace hash and Linux UID.
type Claims struct {
	jwt.RegisteredClaims
	Purpose     string   `json:"purpose"`
	ContainerID string   `json:"container_id"`
	TenantMode  string   `json:"tenant_mode"`
	Namespace   string   `json:"namespace,omitempty"`
	UID         int      `json:"uid"`
	OneShot     bool     `json:"one_shot,omitempty"`
	Permissions []string `json:"permissions"`
}

// Signer issues short-lived Ed25519 tokens on the host daemon.
type Signer struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

// Generate creates a fresh in-memory Ed25519 key pair for host-to-container auth.
func Generate() (*Signer, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Signer{priv: priv, pub: pub}, nil
}

// NewSigner wraps an existing Ed25519 private key.
func NewSigner(priv ed25519.PrivateKey) (*Signer, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ed25519 private key size")
	}
	return &Signer{priv: priv, pub: priv.Public().(ed25519.PublicKey)}, nil
}

// PublicKeyHex returns the lowercase hex-encoded 32-byte Ed25519 public key.
func (s *Signer) PublicKeyHex() string {
	return hex.EncodeToString(s.pub)
}

// Mint signs a short-lived container execution JWT.
func (s *Signer) Mint(c Claims, ttl time.Duration) (string, error) {
	if s == nil || len(s.priv) != ed25519.PrivateKeySize {
		return "", errors.New("signer not initialized")
	}
	if !sandbox.ValidKey(c.Subject) {
		return "", sandbox.BadRequest("invalid workspace subject")
	}
	if c.Namespace != "" && !sandbox.ValidNamespace(c.Namespace) {
		return "", sandbox.BadRequest("invalid namespace")
	}
	if c.ContainerID == "" {
		return "", sandbox.BadRequest("container_id is required")
	}
	if c.TenantMode != "multi" && c.TenantMode != "single" {
		return "", sandbox.BadRequest("tenant_mode must be multi or single")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	now := time.Now().UTC()
	c.Purpose = Purpose
	c.IssuedAt = jwt.NewNumericDate(now.Add(-2 * time.Second))
	c.ExpiresAt = jwt.NewNumericDate(now.Add(ttl))
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	return tok.SignedString(s.priv)
}

// MintControl signs a short-lived host-to-container management token.
func (s *Signer) MintControl(containerID string, ttl time.Duration) (string, error) {
	if s == nil || len(s.priv) != ed25519.PrivateKeySize {
		return "", errors.New("signer not initialized")
	}
	if strings.TrimSpace(containerID) == "" {
		return "", sandbox.BadRequest("container_id is required")
	}
	if ttl <= 0 {
		ttl = time.Minute
	}
	now := time.Now().UTC()
	c := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now.Add(-2 * time.Second)),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
		Purpose:     ControlPurpose,
		ContainerID: containerID,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	return tok.SignedString(s.priv)
}

// Verifier validates container execution JWTs inside runbox-exec.
type Verifier struct {
	pub         ed25519.PublicKey
	containerID string
	tenantMode  string
}

// NewVerifier parses a hex-encoded 32-byte Ed25519 public key.
func NewVerifier(pubHex, containerID, tenantMode string) (*Verifier, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(pubHex))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("RUNBOX_EXEC_PUBLIC_KEY must be a 64-character hex Ed25519 public key")
	}
	if strings.TrimSpace(containerID) == "" {
		return nil, errors.New("container_id is required")
	}
	if tenantMode != "multi" && tenantMode != "single" {
		return nil, errors.New("tenant_mode must be multi or single")
	}
	return &Verifier{pub: ed25519.PublicKey(raw), containerID: containerID, tenantMode: tenantMode}, nil
}

// Verify checks signature, lifetime, container binding and delegated identity.
func (v *Verifier) Verify(ctx context.Context, rawToken string) (context.Context, auth.Token, Claims, error) {
	var claims Claims
	if v == nil {
		return nil, auth.Token{}, claims, sandbox.Unauthorized("verifier unavailable")
	}
	parsed, err := jwt.ParseWithClaims(rawToken, &claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodEdDSA {
			return nil, errors.New("unexpected signing method")
		}
		return v.pub, nil
	}, jwt.WithExpirationRequired(), jwt.WithLeeway(2*time.Second))
	if err != nil || !parsed.Valid {
		return nil, auth.Token{}, claims, sandbox.Unauthorized("invalid or expired execution token")
	}
	if claims.Purpose != Purpose || claims.ContainerID != v.containerID || claims.TenantMode != v.tenantMode {
		return nil, auth.Token{}, claims, sandbox.Forbidden("token scope does not match container")
	}
	if len(claims.Permissions) == 0 {
		return nil, auth.Token{}, claims, sandbox.Forbidden("missing permissions")
	}
	delegatedCtx, err := identity.WithDelegated(ctx, claims.Subject, claims.Namespace, claims.UID, 0)
	if err != nil {
		return nil, auth.Token{}, claims, err
	}
	exp := claims.ExpiresAt.Time
	grant := auth.Grant{
		Purpose:     auth.Business,
		Permissions: claims.Permissions,
		ExpiresAt:   &exp,
	}
	if claims.Namespace != "" {
		grant.Namespaces = []string{claims.Namespace}
	}
	return delegatedCtx, auth.Token{ID: claims.ContainerID, Grant: grant}, claims, nil
}

// VerifyControl validates a host-to-container internal control token.
func (v *Verifier) VerifyControl(rawToken string) error {
	if v == nil {
		return sandbox.Unauthorized("verifier unavailable")
	}
	var claims Claims
	parsed, err := jwt.ParseWithClaims(rawToken, &claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodEdDSA {
			return nil, errors.New("unexpected signing method")
		}
		return v.pub, nil
	}, jwt.WithExpirationRequired(), jwt.WithLeeway(2*time.Second))
	if err != nil || !parsed.Valid {
		return sandbox.Unauthorized("invalid or expired control token")
	}
	if claims.Purpose != ControlPurpose || claims.ContainerID != v.containerID {
		return sandbox.Forbidden("control token scope does not match container")
	}
	return nil
}
