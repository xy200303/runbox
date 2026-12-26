// Package contract declares host bare-disk workspace and transfer capabilities.
package contract

import (
	"context"
	"io"

	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// HostIdentity holds resolved host storage metadata for container pool dispatch.
type HostIdentity struct {
	Key       string
	Group     string
	Namespace string
	Dir       string
	SpaceRoot string
	UID       int
	Budget    admission.Budget
}

type WorkspaceHost interface {
	VolumeID() string
	WorkspacesDir() string
	Ready(ctx context.Context) error
	PrepareHostIdentity(ctx context.Context, id sandbox.Identity, create bool) (HostIdentity, error)
	TouchIdentity(key string)
	AllocateEphemeralUID() int
	PreviewCleanup(seconds int) sandbox.CleanupPreview
	Sweep(ctx context.Context) (int, error)
	ExportWorkspaceTar(ctx context.Context, key string, out io.Writer) (int64, func() error, error)
	AbortExport(key string)
	ImportWorkspaceTar(ctx context.Context, key, namespace string, in io.Reader) (int64, error)
	Tasks(allows func(string) bool) []sandbox.TaskInfo
	TasksScoped(allows func(group, namespace string) bool) []sandbox.TaskInfo
	StopTask(ctx context.Context, id string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error)
	Fence()
}
