package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// TransferRequest authorizes one upload or download of an entire file up to
// MaxBytes. Origin must match the requesting browser's HTTPS origin.
type TransferRequest struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	MaxBytes   int64  `json:"max_bytes"`
	Origin     string `json:"origin,omitempty"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
}

type Transfer struct {
	Token     string    `json:"token"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreateTransfer returns an opaque single-use credential for /v1/path.
// Send only the returned bearer token to the data endpoint.
func (c *Client) CreateTransfer(ctx context.Context, request TransferRequest) (*Transfer, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if _, err := NormalizeRel(request.Path); err != nil {
		return nil, err
	}
	data, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	var out Transfer
	if err := c.doJSON(ctx, http.MethodPost, "/v1/transfers", bytes.NewReader(data), &out); err != nil {
		return nil, err
	}
	return &out, nil
}
