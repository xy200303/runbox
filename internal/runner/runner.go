// Package runner coordinates identity, workspace and process operations.
package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/session"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// Runner shares workspace state without serializing commands or transfers.
type Runner struct {
	sessions   session.Manager
	groups     *resource.Groups
	opts       config.Runner
	log        *slog.Logger
	identities *identity.Registry
	state      *store.Store
	files      *fileops.Pool

	root, workspacesRoot, stateRoot string
	settings                        *settings.Service
	admission                       *resource.Admission
	roots                           sync.Map // identity hash -> *workspaceRoot
	work                            *activities

	stateless        bool
	tenantMode       string
	subjectMu        sync.Mutex
	boundSubject     string
	gvisor           bool
	lastActivityNano atomic.Int64
}

// New opens the persisted identity registry and prepares the data roots.
func New(opts config.Runner, logger *slog.Logger) (*Runner, error) {
	return Open(opts, config.Defaults().Persistence, logger)
}

func Open(opts config.Runner, persistence config.Persistence, logger *slog.Logger) (*Runner, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	if err := executor.CheckCapabilities(opts.AllowMissingCapabilities, logger); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	groups, err := resource.OpenGroups(opts.CgroupRoot)
	if err != nil {
		return nil, err
	}
	if err := groups.EnableNetwork(opts.Network); err != nil {
		return nil, fmt.Errorf("network policy: %w", err)
	}
	runner := &Runner{
		groups:         groups,
		files:          fileops.NewPool(),
		opts:           opts,
		log:            logger,
		root:           root,
		workspacesRoot: filepath.Join(root, "workspaces"),
		stateRoot:      filepath.Join(root, "state"),

		work: newActivities(),
	}
	runner.state, err = store.OpenBackend(root, persistence.DBDriver, persistence.DBDSN)
	if err != nil {
		groups.Close()
		return nil, fmt.Errorf("open state store: %w", err)
	}
	runner.settings, err = settings.Open(runner.state.DB(), opts.GatewayLimits())
	if err != nil {
		_ = runner.state.Close()
		groups.Close()
		return nil, fmt.Errorf("load execution settings: %w", err)
	}
	runner.admission = runner.settings.Admission()
	runner.identities, err = identity.Restore(runner.state, opts.UIDMin, opts.UIDMax, logger)
	if err != nil {
		groups.Close()
		_ = runner.state.Close()
		return nil, err
	}
	if err := runner.verifyWorkspaces(); err != nil {
		_ = runner.Close()
		return nil, err
	}
	return runner, nil
}

// State returns the shared state store for service composition.
func (r *Runner) State() *store.Store { return r.state }

func (r *Runner) Settings() *settings.Service    { return r.settings }
func (r *Runner) Admission() *resource.Admission { return r.admission }
func (r *Runner) IsStateless() bool              { return r != nil && r.stateless }

// Close releases the state database and active helpers.
func (r *Runner) Close() error {
	if r == nil || (r.identities == nil && !r.stateless) {
		return nil
	}
	if r.admission != nil {
		r.admission.Close()
	}
	r.work.close()
	r.files.Close()
	if r.groups.Capabilities().Network {
		r.Fence()
	}
	r.groups.Close()
	if r.identities != nil {
		return r.identities.Close()
	}
	return nil
}

// Enabled satisfies sandbox.Backend.
func (r *Runner) Enabled() bool { return r != nil }

// Ready verifies that the data directories exist and the state directory is
// writable. It is used by GET /ready and is cheap enough for a probe.
func (r *Runner) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.stateless {
		info, err := os.Stat(r.workspacesRoot)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", r.workspacesRoot)
		}
		return nil
	}
	for _, dir := range []string{r.root, r.workspacesRoot, r.stateRoot} {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
	}
	probe, err := os.CreateTemp(r.stateRoot, ".ready-*")
	if err != nil {
		return fmt.Errorf("state directory is not writable: %w", err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	if removeErr != nil {
		return removeErr
	}
	return r.state.Ping(ctx)
}

func resolve(ctx context.Context, id sandbox.Identity) (identity.Caller, error) {
	if ctx.Err() != nil {
		return identity.Caller{}, sandbox.NewError(408, "canceled", "request canceled")
	}
	if c, ok := identity.Verified(ctx); ok {
		if id.ID != "" || id.Namespace != c.Namespace() {
			return identity.Caller{}, sandbox.Forbidden("cannot override delegated identity")
		}
		return c, nil
	}
	return identity.Resolve(id)
}

// prepare runs only on first creation. Read-only requests never
// allocate a UID or recreate a deleted workspace.
func (r *Runner) prepare(caller identity.Caller, group string) (string, int, error) {
	if err := r.admission.CheckAllocation(r.workspacesRoot); err != nil {
		return "", 0, err
	}
	uid, err := r.identities.Assign(caller)
	if err != nil {
		return "", 0, err
	}
	if !executor.CanDropPrivileges() {
		uid = 0
	}
	dir := r.workspace(caller.Key())
	fresh, err := workspace.EnsureRoot(dir, uid)
	if err != nil {
		return "", 0, sandbox.Internal("workspace initialization failed")
	}
	if fresh {
		if _, err = r.files.Do(r.work.ctx, dir, uid, fileops.Request{Group: group, Op: fileops.Initialize}, nil); err != nil {
			_ = os.RemoveAll(dir)
			return "", 0, err
		}
	}
	r.identities.Touch(caller.Key())
	return dir, uid, nil
}

func (r *Runner) workspace(key string) string {
	if r.stateless && r.tenantMode == TenantSingle {
		return r.workspacesRoot
	}
	return filepath.Join(r.workspacesRoot, key)
}

// Check only immediate roots at startup. An unmapped directory must not be
// adopted just because its old UID happens to be the next one in the pool.
func (r *Runner) verifyWorkspaces() error {
	entries, err := os.ReadDir(r.workspacesRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		uid, ok := r.identities.Lookup(entry.Name())
		if !ok || !entry.IsDir() {
			return fmt.Errorf("unmapped or invalid workspace on volume")
		}
		if !executor.CanDropPrivileges() {
			uid = 0
		}
		if err := workspace.VerifyRoot(r.workspace(entry.Name()), uid); err != nil {
			return err
		}
		r.roots.Store(entry.Name(), &workspaceRoot{uid: uid})
	}
	return nil
}

func (r *Runner) LastSeen(key string) time.Time { return r.identities.LastSeen(key) }

// Fence is terminal. Stop active job contexts and drop worker processes before
// releasing a node whose controller lease could no longer be renewed.
func (r *Runner) Fence() {
	if r.admission != nil {
		r.admission.Close()
	}
	r.work.cancel()
	r.files.Close()
	r.roots.Range(func(key, value any) bool {
		var uid int
		var ok bool
		if r.identities != nil {
			uid, ok = r.identities.Lookup(key.(string))
		} else if entry, valid := value.(*workspaceRoot); valid && entry.uid > 0 {
			uid, ok = entry.uid, true
		}
		if ok && executor.CanDropPrivileges() {
			if err := executor.ReapUID(uid); err != nil {
				r.log.Error("worker fencing failed", "error", err)
			}
		}
		return true
	})
}

func (r *Runner) ResourceCapabilities() resource.Capabilities   { return r.groups.Capabilities() }
func (r *Runner) HasGroups() bool                               { return r.groups.Enabled() }
func (r *Runner) GroupUsage(key string) *sandbox.ContainerUsage { return r.groups.Usage(key) }
