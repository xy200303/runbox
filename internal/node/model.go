// Package node owns cluster membership, worker leases and routing credentials.
package node

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

const (
	Pending        = "pending"
	Checking       = "checking"
	Ready          = "ready"
	Draining       = "draining"
	Revoked        = "revoked"
	leaseDuration  = 30 * time.Second
	heartbeatTTL   = 15 * time.Second
	accessLifetime = 15 * time.Minute
)

type Cluster struct {
	Slot       int    `gorm:"primaryKey;autoIncrement:false"`
	ID         string `gorm:"uniqueIndex"`
	Enabled    bool
	Approval   string
	TokenID    string
	Digest     string
	Sealed     []byte
	SealedSeed []byte
	PublicKey  []byte
	PriorKey   []byte
	PriorUntil time.Time
}

type Node struct {
	ID            string `gorm:"primaryKey"`
	Endpoint      string `gorm:"uniqueIndex"`
	VolumeID      string `gorm:"uniqueIndex"`
	Status        string `gorm:"index"`
	Digest        string
	Epoch         string
	Version       string
	Features      map[string]bool `gorm:"serializer:json"`
	CreatedAt     time.Time
	LeaseUntil    *time.Time
	RestoreDigest string
	RestoreUntil  *time.Time
}

// Assignment has exactly one durable owner. Receipt is the worker boot that
// acknowledged this lease. A reboot must synchronize before accepting a route.
type Assignment struct {
	Delivery     string               `json:"delivery"`
	PolicyFailed bool                 `json:"-"`
	Rules        sandbox.PolicyValues `gorm:"-" json:"rules,omitempty"`
	Subject      string               `gorm:"primaryKey;size:64" json:"subject"`
	Namespace    string               `gorm:"index" json:"namespace"`
	NodeID       string               `gorm:"index" json:"node_id"`
	Epoch        string               `json:"epoch"`
	Receipt      string               `json:"-"`
	CreatedAt    time.Time            `json:"-"`
}

type Registration struct {
	Restore  bool            `json:"restore,omitempty"`
	VolumeID string          `json:"volume_id"`
	Endpoint string          `json:"endpoint"`
	Version  string          `json:"version"`
	Features map[string]bool `json:"features"`
}
type Membership struct {
	ClusterID string `json:"cluster_id"`
	NodeID    string `json:"node_id"`
	NodeToken string `json:"node_token"`
	Epoch     string `json:"epoch"`
}
type Heartbeat struct {
	KeyID       string                  `json:"key_id"`
	Revocations string                  `json:"revocations"`
	ClusterID   string                  `json:"cluster_id"`
	VolumeID    string                  `json:"volume_id"`
	Endpoint    string                  `json:"endpoint"`
	Epoch       string                  `json:"epoch"`
	Boot        string                  `json:"boot"`
	Version     string                  `json:"version"`
	Features    map[string]bool         `json:"features"`
	Healthy     bool                    `json:"healthy"`
	Volume      sandbox.VolumeStatus    `json:"volume"`
	Container   *sandbox.ContainerUsage `json:"container,omitempty"`
	Pool        *sandbox.PoolStats      `json:"pool,omitempty"`
	Gateway     resource.Snapshot       `json:"gateway"`
	Received    []Acknowledgement       `json:"received,omitempty"`
}
type Policy struct {
	PriorKey   []byte          `json:"prior_key,omitempty"`
	PriorUntil time.Time       `json:"prior_until,omitzero"`
	Probes     []Probe         `json:"probes,omitempty"`
	Status     string          `json:"status"`
	PublicKey  []byte          `json:"public_key,omitempty"`
	Expires    time.Time       `json:"expires_at,omitempty"`
	Limits     resource.Limits `json:"limits"`
	Leases     []Assignment    `json:"leases,omitempty"`
	Revoked    []string        `json:"revoked,omitempty"`
}
type liveNode struct {
	Heartbeat
	Last time.Time
}

func digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
