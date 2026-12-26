package dto

import "time"

type SessionView struct {
	GrantExpiresAt *time.Time `json:"grant_expires_at,omitempty"`
	Role           string     `json:"role"`
	TokenRole      string     `json:"token_role,omitempty"`
	Groups         []string   `json:"groups,omitempty"`
	Cluster        bool       `json:"cluster"`
	Version        string     `json:"version"`
	TokenID        string     `json:"token_id"`
	TokenPreview   string     `json:"token_preview,omitempty"`
	CSRFToken      string     `json:"csrf_token"`
	Permissions    []string   `json:"permissions"`
	Namespaces     []string   `json:"namespaces,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}
