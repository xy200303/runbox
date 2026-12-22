package sandbox

import (
	"context"
	"encoding/hex"
	"time"
)

// SessionOptions starts a stateful shell, python or node interpreter.
type SessionOptions struct {
	Runtime            string `json:"runtime"`
	IdleTimeoutSeconds int    `json:"idle_timeout_seconds,omitempty"`
	LifetimeSeconds    int    `json:"lifetime_seconds,omitempty"`
}

type SessionCode struct {
	Code           string `json:"code"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type Session struct {
	ID                 string    `json:"id"`
	Runtime            string    `json:"runtime"`
	Status             string    `json:"status"`
	StartedAt          time.Time `json:"started_at"`
	LastActiveAt       time.Time `json:"last_active_at"`
	ExpiresAt          time.Time `json:"expires_at"`
	IdleTimeoutSeconds int       `json:"idle_timeout_seconds"`
}

func (c *Client) CreateSession(ctx context.Context, opts SessionOptions) (Session, error) {
	return requestJSON[Session](ctx, c, "POST", "/v1/sessions", opts)
}
func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	out, err := requestJSON[struct {
		Sessions []Session `json:"sessions"`
	}](ctx, c, "GET", "/v1/sessions", nil)
	return out.Sessions, err
}
func sessionRequest[T any](ctx context.Context, c *Client, method, id, suffix string, in any) (T, error) {
	if _, err := hex.DecodeString(id); len(id) != 32 || err != nil {
		var zero T
		return zero, BadRequest("invalid session ID")
	}
	return requestJSON[T](ctx, c, method, "/v1/sessions/"+id+suffix, in)
}
func (c *Client) Session(ctx context.Context, id string) (Session, error) {
	return sessionRequest[Session](ctx, c, "GET", id, "", nil)
}
func (c *Client) ExecSession(ctx context.Context, id string, code SessionCode) (Result, error) {
	return sessionRequest[Result](ctx, c, "POST", id, "/exec", code)
}
func (c *Client) CloseSession(ctx context.Context, id string) (Session, error) {
	return sessionRequest[Session](ctx, c, "DELETE", id, "", nil)
}
