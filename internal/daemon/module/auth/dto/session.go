package dto

import "time"

type SessionView struct {
	GrantExpiresAt *time.Time `json:"grant_expires_at,omitempty"`
	Role           string     `json:"role"`
	Cluster        bool       `json:"cluster"`
	Version        string     `json:"version"`
	TokenID        string     `json:"token_id"`
	CSRFToken      string     `json:"csrf_token"`
	Permissions    []string   `json:"permissions"`
	Namespaces     []string   `json:"namespaces,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}
