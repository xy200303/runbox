// Package runner coordinates identity, workspace and process operations.
package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// Runner serializes mutations for one caller and bounds global executions.
type Runner struct {
	opts       config.Runner
	log        *slog.Logger
	identities *identity.Registry

	root, workspacesRoot, stateRoot string
	sem                             chan struct{}
	mu                              sync.Mutex
	locks                           map[string]*sync.Mutex
	work                            *activities
}

// New opens the persisted identity registry and prepares the data roots.
func New(opts config.Runner, logger *slog.Logger) (*Runner, error) {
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
	runner := &Runner{
		opts:           opts,
		log:            logger,
		root:           root,
		workspacesRoot: filepath.Join(root, "workspaces"),
		stateRoot:      filepath.Join(root, "state"),
		sem:            make(chan struct{}, opts.MaxConcurrency),
		locks:          map[string]*sync.Mutex{},
		work:           newActivities(),
	}
	// The workspace root must stay traversable but not listable: an identity
	// reaches its own directory by path and must not enumerate the others.
	// The state directory holds the identity table, so it is root-only.
	for _, dir := range []struct {
		path string
		mode os.FileMode
	}{
		{root, 0o755},
		{runner.workspacesRoot, 0o711},
		{runner.stateRoot, 0o700},
	} {
		if err := os.MkdirAll(dir.path, dir.mode); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir.path, err)
		}
		if err := os.Chmod(dir.path, dir.mode); err != nil {
			return nil, fmt.Errorf("chmod %s: %w", dir.path, err)
		}
	}

	runner.identities, err = identity.Open(filepath.Join(runner.stateRoot, "runbox.db"), opts.UIDMin, opts.UIDMax, logger)
	if err != nil {
		return nil, err
	}
	return runner, nil
}

// Close releases the state database.
func (r *Runner) Close() error {
	if r == nil || r.identities == nil {
		return nil
	}
	r.work.close()
	return r.identities.Close()
}

// Enabled satisfies sandbox.Backend.
func (r *Runner) Enabled() bool { return r != nil }

// Ready verifies that the data directories exist and the state directory is
// writable. It is used by GET /ready and is cheap enough for a probe.
func (r *Runner) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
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
	return removeErr
}

func resolve(ctx context.Context, id sandbox.Identity) (identity.Caller, error) {
	if ctx.Err() != nil {
		return identity.Caller{}, sandbox.NewError(408, "canceled", "request canceled")
	}
	return identity.Resolve(id)
}

// prepare runs with the caller's lock held. Read-only requests never
// allocate a UID or recreate a deleted workspace.
func (r *Runner) prepare(caller identity.Caller) (string, int, error) {
	uid, err := r.identities.Assign(caller)
	if err != nil {
		return "", 0, err
	}
	if !executor.CanDropPrivileges() {
		uid = 0
	}
	dir := r.workspace(caller.Key())
	if err := workspace.Ensure(dir, uid); err != nil {
		return "", 0, sandbox.Internal("create workspace: " + err.Error())
	}
	r.identities.Touch(caller.Key())
	return dir, uid, nil
}

func (r *Runner) workspace(key string) string {
	return filepath.Join(r.workspacesRoot, key)
}

func (r *Runner) lockFor(key string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	lock, ok := r.locks[key]
	if !ok {
		lock = &sync.Mutex{}
		r.locks[key] = lock
	}
	return lock
}
