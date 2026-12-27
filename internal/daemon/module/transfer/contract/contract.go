// Package contract declares host bare-disk workspace and transfer capabilities.
package contract

import (
	"context"
	"io"
	"time"

	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// HostIdentity holds resolved host storage metadata for container pool dispatch.
type Migration struct{ ID, Subject, Group, Namespace string }

type HostIdentity struct {
	Release   func()
	Key       string
	Group     string
	Namespace string
	Dir       string
	SpaceRoot string
	UID       int
	Budget    admission.Budget
}

const MaxEditorBytes = 1 << 20

type AdminTransfer struct {
	Method    string     `json:"method"`
	ParentID  string     `json:"parent_id"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Origin    string     `json:"origin,omitempty"`
	Endpoint  string     `json:"endpoint"`
}

type AdminFileRequest struct {
	Operation *sandbox.FileOperation `json:"operation,omitempty"`
	Transfer  *AdminTransfer         `json:"transfer,omitempty"`
	Key       string                 `json:"key"`
	Path      string                 `json:"path"`
	Offset    int                    `json:"offset,omitempty"`
	Text      bool                   `json:"text,omitempty"`
	Content   *[]byte                `json:"content,omitempty"` // nil reads, a non-nil empty slice clears the file
}

func (r AdminFileRequest) Action() string {
	if r.Operation != nil {
		return "workspace." + r.Operation.Action
	}
	if r.Transfer != nil {
		if r.Transfer.Method == "PUT" {
			return "workspace.upload"
		}
		return "workspace.download"
	}
	if r.Content != nil {
		return "workspace.write"
	}
	if r.Text {
		return "workspace.read"
	}
	return "workspace.browse"
}

type AdminFileResult struct {
	Transfer  *sandbox.WorkspaceTransfer `json:"transfer,omitempty"`
	Outcomes  []sandbox.FileOutcome      `json:"outcomes,omitempty"`
	Directory sandbox.DirectoryPage      `json:"directory"`
	Content   []byte                     `json:"content,omitempty"`
}

type WorkspaceHost interface {
	History() monitor.Sample
	AdminFile(context.Context, AdminFileRequest) (AdminFileResult, error)
	VolumeID() string
	WorkspacesDir() string
	Ready(ctx context.Context) error
	PrepareHostIdentity(ctx context.Context, id sandbox.Identity, create bool) (HostIdentity, error)
	TouchIdentity(key string)
	AllocateEphemeralUID() int
	PreviewCleanup(seconds int) sandbox.CleanupPreview
	Sweep(ctx context.Context) (int, error)

	ExportWorkspaceTar(context.Context, Migration, io.Writer, func() error) (int64, error)
	ImportWorkspaceTar(context.Context, Migration, io.Reader) (int64, error)
	FinishMigration(context.Context, Migration, string) error
	Tasks(allows func(string) bool) []sandbox.TaskInfo
	TasksScoped(allows func(group, namespace string) bool) []sandbox.TaskInfo
	StopTask(ctx context.Context, id string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error)
	Fence()
}
