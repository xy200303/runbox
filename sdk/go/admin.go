package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// AdminClient has no workspace selector or execution methods.
type AdminClient struct{ transport *Client }

type AdminClientOptions struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

type TokenGrant struct {
	Purpose     string     `json:"purpose"`
	Permissions []string   `json:"permissions"`
	Namespaces  []string   `json:"namespaces,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type RevocationStatus struct {
	AccessUntil time.Time `json:"access_until"`
	Workers     int       `json:"workers"`
	Confirmed   int       `json:"confirmed"`
}

type TokenInfo struct {
	Revocation *RevocationStatus `json:"revocation,omitempty"`
	TokenGrant
	ID         string     `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// IssuedToken contains a secret only returned by create and rotate.
type IssuedToken struct {
	TokenInfo
	Token string `json:"token"`
}

type AuditEvent struct {
	ID          uint64    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	RequestID   string    `json:"request_id"`
	Actor       string    `json:"actor"`
	Action      string    `json:"action"`
	Target      string    `json:"target"`
	Changes     string    `json:"changes,omitempty"`
	Replacement string    `json:"replacement,omitempty"`
	Namespaces  []string  `json:"namespaces,omitempty"`
}

func NewAdminClient(opts AdminClientOptions) (*AdminClient, error) {
	if strings.TrimSpace(opts.Token) == "" {
		return nil, BadRequest("management token required")
	}
	transport, err := NewClient(ClientOptions{BaseURL: opts.BaseURL, Token: opts.Token, HTTPClient: opts.HTTPClient})
	if err != nil {
		return nil, err
	}
	return &AdminClient{transport: transport}, nil
}

func (a *AdminClient) OpenAPI(ctx context.Context) (json.RawMessage, error) {
	var result json.RawMessage
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/openapi.json", nil, &result)
	return result, err
}

func (a *AdminClient) ListTokens(ctx context.Context) ([]TokenInfo, error) {
	var result struct {
		Tokens []TokenInfo `json:"tokens"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/tokens", nil, &result)
	return result.Tokens, err
}

func (a *AdminClient) CreateToken(ctx context.Context, grant TokenGrant) (IssuedToken, error) {
	var result IssuedToken
	data, err := json.Marshal(grant)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tokens", bytes.NewReader(data), &result)
	return result, err
}

func validTokenID(id string) bool {
	return strings.HasPrefix(id, "tok_") && len(id) > 4 && ValidNamespace(id)
}

func (a *AdminClient) RotateToken(ctx context.Context, id string) (IssuedToken, error) {
	var result IssuedToken
	if !validTokenID(id) {
		return result, BadRequest("invalid token id")
	}
	err := a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tokens/"+id+"/rotate", nil, &result)
	return result, err
}

func (a *AdminClient) RevokeToken(ctx context.Context, id string) error {
	if !validTokenID(id) {
		return BadRequest("invalid token id")
	}
	return a.transport.doJSON(ctx, http.MethodDelete, "/admin/v1/tokens/"+id, nil, nil)
}

func (a *AdminClient) ListAudit(ctx context.Context) ([]AuditEvent, error) {
	var result struct {
		Events []AuditEvent `json:"events"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/audit", nil, &result)
	return result.Events, err
}

// VolumeStatus measures the filesystem once, never the number of files belonging to
// any user. A filesystem may report no inode accounting at all.
type VolumeStatus struct {
	Available         bool   `json:"available"`
	BytesFree         uint64 `json:"bytes_free"`
	BytesTotal        uint64 `json:"bytes_total"`
	InodesFree        uint64 `json:"inodes_free"`
	InodesTotal       uint64 `json:"inodes_total"`
	AllocationBlocked bool   `json:"allocation_blocked"`
	Reason            string `json:"reason,omitempty"`
}

type AdmissionLimits struct {
	RetentionSeconds       int `json:"retention_seconds"`
	SweepIntervalSeconds   int `json:"sweep_interval_seconds"`
	MinFreeBytes           int `json:"min_free_bytes"`
	MinFreeInodes          int `json:"min_free_inodes"`
	MaxConcurrency         int `json:"max_concurrency"`
	MaxIdentityConcurrency int `json:"max_identity_concurrency"`
	MaxQueue               int `json:"max_queue"`
}

type Settings struct {
	Volume    VolumeStatus    `json:"volume"`
	Defaults  AdmissionLimits `json:"defaults"`
	Overrides map[string]int  `json:"overrides"`
	Effective struct {
		AdmissionLimits
		Admitted           uint64 `json:"admitted"`
		Waited             uint64 `json:"waited"`
		WaitUS             uint64 `json:"wait_us"`
		AllocationRejected uint64 `json:"allocation_rejected"`
		Running            int    `json:"running"`
		Queued             int    `json:"queued"`
		Rejected           uint64 `json:"rejected"`
		Canceled           uint64 `json:"canceled"`
	} `json:"effective"`
}

type CleanupPreview struct {
	RetentionSeconds int  `json:"retention_seconds"`
	Eligible         int  `json:"eligible"`
	Active           int  `json:"active"`
	Partial          bool `json:"partial"`
}

func (a *AdminClient) PreviewCleanup(ctx context.Context, retentionSeconds int) (CleanupPreview, error) {
	var result CleanupPreview
	body, err := json.Marshal(map[string]int{"retention_seconds": retentionSeconds})
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/settings/preview", bytes.NewReader(body), &result)
	return result, err
}

func (a *AdminClient) GetSettings(ctx context.Context) (Settings, error) {
	var result Settings
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/settings", nil, &result)
	return result, err
}

// UpdateSettings sets integer limits. A nil value clears just that override.
func (a *AdminClient) UpdateSettings(ctx context.Context, patch map[string]*int) (Settings, error) {
	var result Settings
	data, err := json.Marshal(patch)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/settings", bytes.NewReader(data), &result)
	return result, err
}
