package runner

import (
	"context"

	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// ReadText reads the current file without allocating a new identity.
func (r *Runner) ReadText(ctx context.Context, id sandbox.Identity, path string, q workspace.TextRange) (workspace.TextPage, error) {
	result, err := r.existing(ctx, id, fileops.Request{Op: fileops.ReadText, Path: path, Query: q, Limit: min(r.opts.MaxUploadBytes, workspace.MaxTextBytes)})
	return result.Page, err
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
	use, err := r.acquire(ctx, caller, true)
	if err != nil {
		return false, err
	}
	defer use.release()
	result, err := r.files.Do(ctx, use.dir, use.uid, fileops.Request{Group: use.group, Op: fileops.ChangeText, Path: path, Change: change, Limit: min(use.budget.Upload(r.opts.MaxUploadBytes), workspace.MaxTextBytes)}, nil)
	return result.Created, err
}
