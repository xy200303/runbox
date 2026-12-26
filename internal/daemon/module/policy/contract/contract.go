// Package contract declares admission gateway, policy, and audit contracts.
package contract

import (
	"context"
	"time"

	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Overrides struct {
	RetentionSeconds       *int `json:"retention_seconds,omitempty"`
	SweepIntervalSeconds   *int `json:"sweep_interval_seconds,omitempty"`
	MinFreeBytes           *int `json:"min_free_bytes,omitempty"`
	MinFreeInodes          *int `json:"min_free_inodes,omitempty"`
	MaxConcurrency         *int `json:"max_concurrency,omitempty"`
	MaxIdentityConcurrency *int `json:"max_identity_concurrency,omitempty"`
	MaxQueue               *int `json:"max_queue,omitempty"`
}

type View struct {
	Defaults  admission.Limits   `json:"defaults"`
	Overrides Overrides          `json:"overrides"`
	Effective admission.Snapshot `json:"effective"`
}

type Capabilities struct {
	Kernel  bool
	Network bool
}

type AuditEvent struct {
	ID          uint64    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	RequestID   string    `json:"request_id"`
	Actor       string    `json:"actor"`
	Action      string    `json:"action"`
	Target      string    `json:"target"`
	Group       string    `json:"group,omitempty"`
	Changes     string    `json:"changes,omitempty"`
	Replacement string    `json:"replacement,omitempty"`
	Namespaces  []string  `json:"namespaces,omitempty"`
}

type Gateway interface {
	Admission() *admission.Admission
	View() View
	RulesFor(scope admission.Scope) sandbox.PolicyValues
	RecordAudit(ctx context.Context, e AuditEvent) error
	ListAudit(ctx context.Context, covers func([]string) bool) ([]AuditEvent, error)
}
