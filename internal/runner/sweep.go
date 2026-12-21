package runner

import (
	"context"
	"os"
	"time"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// DeleteWorkspace removes the mutable workspace and frees the identity's UID.
// Nothing in the workspace survives, so the next request starts from an empty
// directory with a freshly allocated UID.
func (r *Runner) DeleteWorkspace(ctx context.Context, id sandbox.Identity) error {
	caller, err := resolve(ctx, id)
	if err != nil {
		return err
	}
	key := caller.Key()
	lock := r.lockFor(key)
	lock.Lock()
	defer lock.Unlock()
	if !r.work.clear(key) {
		return sandbox.Conflict("busy", "stop active jobs and terminals before deleting the workspace")
	}
	if err := os.RemoveAll(r.workspace(key)); err != nil {
		return sandbox.Internal("remove workspace: " + err.Error())
	}
	if err := r.identities.Release(key, executor.ReapUID); err != nil {
		return sandbox.Internal("release identity: " + err.Error())
	}
	r.log.Info("workspace deleted", "key", key, "mode", id.Mode(), "namespace", id.Namespace, "principal", id.Principal)
	return nil
}

// Sweep removes workspaces that have been idle for longer than the retention
// window. It skips identities with an execution in flight.
func (r *Runner) Sweep(ctx context.Context) (int, error) {
	r.work.expire(time.Now())
	entries, err := os.ReadDir(r.workspacesRoot)
	if err != nil {
		return 0, err
	}
	swept := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return swept, err
		}
		if !entry.IsDir() || !sandbox.ValidKey(entry.Name()) {
			continue
		}
		key := entry.Name()
		lock := r.lockFor(key)
		if !lock.TryLock() {
			continue
		}
		if r.work.inUse(key) {
			lock.Unlock()
			continue
		}
		dir := r.workspace(key)
		idle, err := workspace.LastModified(dir)
		expired := err == nil && time.Since(idle) > r.opts.Retention
		if expired && r.work.clear(key) {
			if removeErr := os.RemoveAll(dir); removeErr == nil {
				swept++
				r.log.Info("workspace expired", "key", key, "idle", time.Since(idle).String())
				if releaseErr := r.identities.Release(key, executor.ReapUID); releaseErr != nil {
					r.log.Warn("release identity failed", "key", key, "error", releaseErr.Error())
				}
			}
		}
		lock.Unlock()
	}
	return swept, nil
}
