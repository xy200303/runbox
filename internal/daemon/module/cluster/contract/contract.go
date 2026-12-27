// Package contract declares cluster control-plane and worker node contracts.
package contract

import (
	"context"

	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type AssignmentInfo struct {
	Subject   string
	Namespace string
	NodeID    string
	Epoch     string
}

// MonitorScope is applied before aggregation and pagination. Nil means unrestricted.
type MonitorScope struct {
	Groups     []string
	Namespaces []string
}

type MonitorResult struct {
	Overview   sandbox.Overview
	Namespaces []sandbox.NamespaceInfo
	Tasks      []sandbox.TaskInfo
}

type NodeAuthorizer interface {
	Authorize(ctx context.Context, raw string) (context.Context, authcontract.Token, error)
	CheckTransfer(ctx context.Context, parent, subject, namespace string) error
	AuthorizeImport(ctx context.Context, raw string) (transfercontract.Migration, error)
	Ready() bool
}

type ControlPlane interface {
	Insights(context.Context, monitor.Query) (sandbox.Insights, error)
	AdminFile(ctx context.Context, scope MonitorScope, req transfercontract.AdminFileRequest, actor, requestID string) (transfercontract.AdminFileResult, error)
	NotifyWorkers()
	Revocations(ctx context.Context, tokens []authcontract.Token) error
	PreviewCleanup(ctx context.Context, seconds int) (sandbox.CleanupPreview, error)
	Monitor(ctx context.Context, scope MonitorScope, kind string) (MonitorResult, error)
	Identities(ctx context.Context, scope MonitorScope, after string, limit int) (sandbox.IdentityPage, error)
	StopTask(ctx context.Context, scope MonitorScope, id, actor, requestID string) (sandbox.TaskInfo, error)
	Owner(ctx context.Context, key string) (AssignmentInfo, error)
	InvalidateLeases(ctx context.Context, scope admission.Scope) error
	NodesSnapshot(ctx context.Context) ([]sandbox.NodeStatus, sandbox.JoinConfig, error)
}
