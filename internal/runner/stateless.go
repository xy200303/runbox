package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

const (
	TenantMulti  = "multi"
	TenantSingle = "single"
)

// StatelessConfig configures an in-container executor without local SQLite.
type StatelessConfig struct {
	TenantMode string
	Subject    string
}

// OpenStateless starts a pure execution runner backed solely by host-verified
// identity and UID claims.
func OpenStateless(opts config.Runner, mode StatelessConfig, logger *slog.Logger) (*Runner, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if mode.TenantMode == "" {
		mode.TenantMode = TenantMulti
	}
	if mode.TenantMode != TenantMulti && mode.TenantMode != TenantSingle {
		return nil, fmt.Errorf("invalid tenant mode %q: expected multi or single", mode.TenantMode)
	}
	if mode.Subject != "" && !sandbox.ValidKey(mode.Subject) {
		return nil, fmt.Errorf("invalid bound subject %q", mode.Subject)
	}
	if mode.TenantMode == TenantMulti && mode.Subject != "" {
		return nil, fmt.Errorf("multi-tenant executor cannot bind a fixed subject")
	}
	if logger == nil {
		logger = slog.Default()
	}
	gvisor := executor.IsGVisor()
	if gvisor {
		if opts.CgroupRoot != "" || opts.Network != (resource.NetworkConfig{}) {
			logger.Info("gVisor kernel detected; skipping delegated cgroup v2 and eBPF initialization")
		}
		opts.CgroupRoot = ""
		opts.Network = resource.NetworkConfig{}
	}
	if err := executor.CheckCapabilities(opts.AllowMissingCapabilities, logger); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	if err := os.MkdirAll(root, 0711); err != nil {
		return nil, fmt.Errorf("prepare root: %w", err)
	}
	groups, err := resource.OpenGroups(opts.CgroupRoot)
	if err != nil {
		return nil, err
	}
	if err := groups.EnableNetwork(opts.Network); err != nil {
		groups.Close()
		return nil, fmt.Errorf("network policy: %w", err)
	}
	r := &Runner{
		groups:         groups,
		files:          fileops.NewPool(),
		opts:           opts,
		log:            logger,
		root:           root,
		workspacesRoot: root,
		admission:      resource.New(opts.GatewayLimits()),
		work:           newActivities(),
		stateless:      true,
		tenantMode:     mode.TenantMode,
		boundSubject:   mode.Subject,
		gvisor:         gvisor,
	}
	r.lastActivityNano.Store(time.Now().UnixNano())
	return r, nil
}

func (r *Runner) IsGVisor() bool     { return r != nil && r.gvisor }
func (r *Runner) TenantMode() string { return r.tenantMode }

func (r *Runner) BoundSubject() string {
	r.subjectMu.Lock()
	defer r.subjectMu.Unlock()
	return r.boundSubject
}

func (r *Runner) checkSingleTenant(key string) error {
	if r.tenantMode != TenantSingle {
		return nil
	}
	r.subjectMu.Lock()
	defer r.subjectMu.Unlock()
	if r.boundSubject == "" {
		r.boundSubject = key
		return nil
	}
	if r.boundSubject != key {
		return sandbox.Forbidden("workspace identity does not match single-tenant container")
	}
	return nil
}

func (r *Runner) effectiveStatelessUID(caller identity.Caller) (int, error) {
	if !executor.CanDropPrivileges() {
		return 0, nil
	}
	uid := caller.UID()
	if uid < r.opts.UIDMin || uid > r.opts.UIDMax {
		return 0, sandbox.Unauthorized("delegated UID is outside the configured pool")
	}
	return uid, nil
}

func (r *Runner) adoptExistingStateless(caller identity.Caller) error {
	uid, err := r.effectiveStatelessUID(caller)
	if err != nil {
		return err
	}
	dir := r.workspace(caller.Key())
	if err := workspace.VerifyRoot(dir, uid); err != nil {
		return err
	}
	if r.tenantMode == TenantSingle {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) == 0 {
			return os.ErrNotExist
		}
	}
	r.roots.LoadOrStore(caller.Key(), &workspaceRoot{uid: uid})
	return nil
}

func (r *Runner) prepareStateless(caller identity.Caller, group string) (string, int, error) {
	if err := r.admission.CheckAllocation(r.workspacesRoot); err != nil {
		return "", 0, err
	}
	uid, err := r.effectiveStatelessUID(caller)
	if err != nil {
		return "", 0, err
	}
	dir := r.workspace(caller.Key())
	var fresh bool
	if r.tenantMode == TenantSingle {
		fresh, err = workspace.EnsureSingleRoot(dir, uid)
	} else {
		fresh, err = workspace.EnsureRoot(dir, uid)
	}
	if err != nil {
		return "", 0, sandbox.Internal("workspace initialization failed")
	}
	if fresh {
		if _, err = r.files.Do(r.work.ctx, dir, uid, fileops.Request{Group: group, Op: fileops.Initialize}, nil); err != nil {
			if r.tenantMode == TenantMulti {
				_ = os.RemoveAll(dir)
			}
			return "", 0, err
		}
	}
	return dir, uid, nil
}

// ActivitySnapshot returns live execution counters for idle eviction decisions.
func (r *Runner) ActivitySnapshot() sandbox.ExecutorState {
	state := sandbox.ExecutorState{
		TenantMode:     r.tenantMode,
		BoundSubject:   r.BoundSubject(),
		GVisor:         r.gvisor,
		ActiveSessions: r.sessions.Count(),
	}
	if ts := r.lastActivityNano.Load(); ts > 0 {
		state.LastActivityUnixMilli = ts / int64(time.Millisecond)
	}
	r.work.mu.Lock()
	for _, n := range r.work.active {
		if n > 0 {
			state.ActiveOps += n
		}
	}
	r.work.mu.Unlock()

	r.work.jobsMu.Lock()
	r.work.trimLocked(time.Now())
	for _, j := range r.work.jobs {
		if j.snapshot().Status == "running" {
			state.RunningJobs++
		}
	}
	r.work.jobsMu.Unlock()
	return state
}

// EvictWorkspace detaches cached file helpers and terminates remaining
// container-local processes for an identity before host-side deletion or
// tier migration. It never removes workspace files on disk.
func (r *Runner) EvictWorkspace(ctx context.Context, key string, uid int, force bool) error {
	if !sandbox.ValidKey(key) {
		return sandbox.BadRequest("invalid identity hash")
	}
	if force {
		r.sessions.CloseOwner(ctx, key)
		r.cancelJobsForOwner(key)
	}
	if !r.work.beginRemoval(key) {
		return sandbox.Conflict("busy", "workspace has active operations")
	}
	defer r.work.endRemoval(key, true)

	r.files.Drop(r.workspace(key))
	if prev, ok := r.roots.LoadAndDelete(key); ok && uid == 0 {
		if entry, valid := prev.(*workspaceRoot); valid {
			uid = entry.uid
		}
	}
	if uid > 0 && executor.CanDropPrivileges() {
		if err := executor.ReapUID(uid); err != nil {
			return err
		}
	}
	return r.groups.Remove(key)
}

func (r *Runner) cancelJobsForOwner(key string) {
	var running []*job
	r.work.jobsMu.Lock()
	for _, j := range r.work.jobs {
		if j.owner == key && j.snapshot().Status == "running" {
			running = append(running, j)
		}
	}
	r.work.jobsMu.Unlock()
	for _, j := range running {
		j.cancel()
		<-j.done
	}
}
