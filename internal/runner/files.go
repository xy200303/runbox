package runner

import (
	"context"
	"fmt"
	"io"

	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// SaveFile streams an upload into the caller's private workspace.
func (r *Runner) SaveFile(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (string, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return "", err
	}
	if size > r.opts.MaxUploadBytes {
		return "", sandbox.TooLarge(fmt.Sprintf("file exceeds the %d byte upload limit", r.opts.MaxUploadBytes))
	}
	lock := r.lockFor(caller.Key())
	lock.Lock()
	defer lock.Unlock()

	dir, uid, err := r.prepare(caller)
	if err != nil {
		return "", err
	}
	return workspace.SaveFile(dir, uid, name, reader, r.opts.MaxUploadBytes)
}

// OpenPath serves a file by workspace-relative path, which is what an agent
// sees when it runs `ls` in the sandbox.
func (r *Runner) OpenPath(ctx context.Context, id sandbox.Identity, relPath string) (io.ReadCloser, string, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, "", err
	}
	return workspace.OpenPath(r.workspace(caller.Key()), relPath)
}

// List returns one directory level of the workspace.
func (r *Runner) List(ctx context.Context, id sandbox.Identity, relPath string) ([]sandbox.ListEntry, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	return workspace.List(r.workspace(caller.Key()), relPath)
}

// BatchFiles resolves relative paths inside the identity workspace and returns
// the regular files they contain. Directories are walked without following
// symlinks.
func (r *Runner) BatchFiles(ctx context.Context, id sandbox.Identity, paths []string) ([]workspace.BatchFile, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	return workspace.BatchFiles(ctx, r.workspace(caller.Key()), paths, r.opts.MaxBatchFiles, r.opts.MaxBatchBytes)
}

// Remove deletes one workspace path. It is the escape hatch for a workspace
// that is over quota: no command can run, so the caller frees space directly.
func (r *Runner) Remove(ctx context.Context, id sandbox.Identity, relPath string) error {
	caller, err := resolve(ctx, id)
	if err != nil {
		return err
	}
	lock := r.lockFor(caller.Key())
	lock.Lock()
	defer lock.Unlock()
	return workspace.Remove(r.workspace(caller.Key()), relPath)
}
