package runner

import (
	"context"
	"os"
	"time"

	"github.com/xy200303/runbox/internal/executor"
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
	if !r.work.beginRemoval(key) {
		return sandbox.Conflict("busy", "workspace has active operations")
	}
	removed := false
	defer func() { r.work.endRemoval(key, removed) }()
	if err := r.cleanup(key); err != nil {
		return sandbox.Internal("workspace cleanup failed")
	}
	removed = true
	r.log.Info("workspace deleted", "key", key, "namespace", id.Namespace)
	return nil
}

// Stop any surviving processes before deleting files. Release the UID only
// after successful removal and deletion of the persistent assignment.
func (r *Runner) cleanup(key string) error {
	r.files.Drop(r.workspace(key))
	r.roots.Delete(key)
	return r.identities.Release(key, func(uid int) error {
		if err := executor.ReapUID(uid); err != nil {
			return err
		}
		if err := r.groups.Remove(key); err != nil {
			return err
		}
		return os.RemoveAll(r.workspace(key))
	})
}

// PreviewCleanup only inspects the in-memory registry and active references.
func (r *Runner) PreviewCleanup(seconds int) sandbox.CleanupPreview {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	if r.identities == nil {
		return result
	}
	cutoff := time.Now().Add(-time.Duration(seconds) * time.Second)
	for _, key := range r.identities.IdleBefore(cutoff) {
		r.work.mu.Lock()
		active := r.work.active[key] != 0
		r.work.mu.Unlock()
		if active {
			result.Active++
		} else if seen := r.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			result.Eligible++
		}
	}
	return result
}

func (r *Runner) Sweep(ctx context.Context) (int, error) {
	return r.sweepAt(ctx, time.Now())
}

func (r *Runner) sweepAt(ctx context.Context, now time.Time) (int, error) {
	r.work.expire(now)
	if r.identities == nil {
		return 0, nil
	}
	retention := r.opts.Retention
	if r.admission != nil {
		if seconds := r.admission.Snapshot().RetentionSeconds; seconds > 0 {
			retention = time.Duration(seconds) * time.Second
		}
	}
	cutoff := now.Add(-retention)
	swept := 0
	for _, key := range r.identities.IdleBefore(cutoff) {
		if err := ctx.Err(); err != nil {
			return swept, err
		}
		if !r.work.beginRemoval(key) {
			continue
		}
		removed := false
		if seen := r.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			if err := r.cleanup(key); err != nil {
				r.log.Warn("workspace cleanup failed", "key", key, "error", err)
			} else {
				removed = true
				swept++
				r.log.Info("workspace expired", "key", key, "idle", now.Sub(seen).String())
			}
		}
		r.work.endRemoval(key, removed)
	}
	return swept, nil
}
