// Package contract declares the host Docker container pool and UDS/vsock dispatch contract.
package contract

import (
	"context"
	"net/http"
	"time"

	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// SpacePoolSpec carries optional per-group container pool overrides derived from GroupSpec.
type SpacePoolSpec struct {
	Group       string
	HasMounts   bool
	PoolKey     string
	SpaceRoot   string
	Image       string
	CPUs        float64
	MemoryMB    int64
	PIDs        int64
	NetworkNone bool
	NetworkMode string
	Runtime     string
	IdleTTL     time.Duration
}

// DispatchRequest carries host-verified identity and isolation selection for one container request.
type DispatchRequest struct {
	Key         string
	Group       string
	Namespace   string
	Workspace   string
	UID         int
	Isolation   string
	Stateless   bool
	NetworkNone bool
	NetworkMode string
	Runtime     string
	IdleTTL     time.Duration
	Permissions []string
	Space       SpacePoolSpec
	OnActivity  func(key string)
}

type Manager interface {
	Load() sandbox.Workload
	Observe(context.Context, bool) monitor.PoolSample
	Stats() sandbox.PoolStats
	Ready() error
	ServeHTTP(w http.ResponseWriter, r *http.Request, req DispatchRequest)
	Tasks(ctx context.Context, allows func(namespace string) bool) []sandbox.TaskInfo
	TasksScoped(ctx context.Context, allows func(group, namespace string) bool) []sandbox.TaskInfo
	StopTask(ctx context.Context, jobID string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error)
	PublishPolicy(ctx context.Context, scope admission.Scope, values sandbox.PolicyValues)
	EvictIdentity(ctx context.Context, key string, uid int, force bool) error
	EvictSpace(ctx context.Context, spaceName string)
}
