package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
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
	Token     string    `json:"token,omitempty"`
	URL       string    `json:"url,omitempty"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreateTransfer returns an opaque single-use credential for /v1/path.
// Send only the returned bearer token to the data endpoint.
func (c *Client) CreateTransfer(ctx context.Context, request TransferRequest) (*Transfer, error) {
	return c.transfer(ctx, request, false)
}

// Presign returns a one-use PUT or GET URL. Only this URL goes to the browser.
func (c *Client) Presign(ctx context.Context, request TransferRequest) (string, error) {
	result, err := c.transfer(ctx, request, true)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(result.URL, "/v1/path?") && c.routes == nil {
		return c.baseURL + result.URL, nil
	}
	if !strings.HasPrefix(result.URL, "https://") {
		return "", errors.New("missing or invalid Runbox presigned URL")
	}
	return result.URL, nil
}

func (c *Client) transfer(ctx context.Context, request TransferRequest, presign bool) (*Transfer, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if _, err := NormalizeRel(request.Path); err != nil {
		return nil, err
	}
	data, err := json.Marshal(struct {
		TransferRequest
		Presign bool `json:"presign,omitempty"`
	}{request, presign})
	if err != nil {
		return nil, err
	}
	var out Transfer
	if err := c.doJSON(ctx, http.MethodPost, "/v1/transfers", bytes.NewReader(data), &out); err != nil {
		return nil, err
	}
	return &out, nil
}
