package runner

import (
	"context"

	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// ReadText reads the current file without allocating a new identity.
func (r *Runner) ReadText(ctx context.Context, id sandbox.Identity, path string, q workspace.TextRange) (workspace.TextPage, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return workspace.TextPage{}, err
	}
	lock := r.lockFor(caller.Key())
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return workspace.TextPage{}, err
	}
	return workspace.ReadText(r.workspace(caller.Key()), path, q, min(r.opts.MaxUploadBytes, workspace.MaxTextBytes))
}

// ChangeText returns true when the operation created a new file.
func (r *Runner) ChangeText(ctx context.Context, id sandbox.Identity, path string, change workspace.TextChange) (bool, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return false, err
	}
	if _, err := sandbox.NormalizeRel(path); err != nil {
		return false, err
	}
	lock := r.lockFor(caller.Key())
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	dir, uid, err := r.prepare(caller)
	if err != nil {
		return false, err
	}
	return workspace.ChangeText(dir, path, uid, change, min(r.opts.MaxUploadBytes, workspace.MaxTextBytes), r.opts.QuotaBytes)
}
