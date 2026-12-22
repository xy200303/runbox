package runner

import (
	"context"
	"fmt"
	"io"
	"path"

	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/sdk/go"
)

// SaveFile streams an upload into the caller's private workspace.
func (r *Runner) SaveFile(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (string, error) {
	_, err := r.WritePath(ctx, id, name, reader, size)
	if err != nil {
		return "", err
	}
	return name, nil
}

// WritePath returns whether it created a new file.
func (r *Runner) WritePath(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (bool, error) {
	if _, err := sandbox.NormalizeRel(name); err != nil {
		return false, err
	}
	caller, err := resolve(ctx, id)
	if err != nil {
		return false, err
	}
	if reader == nil {
		return false, sandbox.BadRequest("missing upload reader")
	}
	limit := r.opts.MaxUploadBytes
	if caller.TransferLimit() > 0 {
		limit = min(limit, caller.TransferLimit())
	}
	if size > limit {
		return false, sandbox.TooLarge(fmt.Sprintf("file exceeds the %d byte upload limit", limit))
	}
	use, err := r.acquire(ctx, caller, true)
	if err != nil {
		return false, err
	}
	defer use.release()
	limit = use.budget.Upload(limit)
	if size > limit {
		return false, sandbox.TooLarge("file exceeds upload policy")
	}
	result, err := r.files.Do(ctx, use.dir, use.uid, fileops.Request{Group: use.group, Op: fileops.Put, Path: name, Limit: limit, Restricted: caller.TransferLimit() > 0}, reader)
	return result.Created, err
}

// Keep the UID and gateway permit until the caller closes the stream.
func (r *Runner) openExisting(ctx context.Context, id sandbox.Identity, req fileops.Request) (*fileops.Handle, func(), error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	use, err := r.acquire(ctx, caller, false)
	if err != nil {
		return nil, nil, err
	}
	if req.Op == fileops.Get && caller.TransferLimit() > 0 {
		req.Restricted = true
		req.Limit = caller.TransferLimit()
	}
	req.Group = use.group
	if req.Op == fileops.ReadText && use.budget.StdoutBytes > 0 {
		if req.Query.MaxBytes <= 0 || req.Query.MaxBytes > use.budget.StdoutBytes {
			req.Query.MaxBytes = use.budget.StdoutBytes
		}
	}
	h, err := r.files.Start(ctx, use.dir, use.uid, req, nil)
	if err != nil {
		use.release()
		return nil, nil, err
	}
	return h, use.release, nil
}

func (r *Runner) existing(ctx context.Context, id sandbox.Identity, req fileops.Request) (fileops.Result, error) {
	h, release, err := r.openExisting(ctx, id, req)
	if err != nil {
		return fileops.Result{}, err
	}
	defer release()
	return h.Result, h.Close()
}

func (r *Runner) OpenPath(ctx context.Context, id sandbox.Identity, rel string) (io.ReadCloser, string, error) {
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return nil, "", err
	}
	h, release, err := r.openExisting(ctx, id, fileops.Request{Op: fileops.Get, Path: rel})
	if err != nil {
		return nil, "", err
	}
	return h.Download(release), path.Base(rel), nil
}

func (r *Runner) List(ctx context.Context, id sandbox.Identity, rel string) ([]sandbox.ListEntry, error) {
	result, err := r.existing(ctx, id, fileops.Request{Op: fileops.List, Path: rel})
	return result.Entries, err
}

// Archive validates all files under the workspace UID before streaming.
func (r *Runner) Archive(ctx context.Context, id sandbox.Identity, paths []string, writer io.Writer) (int64, error) {
	h, release, err := r.openExisting(ctx, id, fileops.Request{Op: fileops.Archive, Paths: paths, Limit: r.opts.MaxBatchBytes, MaxFiles: r.opts.MaxBatchFiles})
	if err != nil {
		return 0, err
	}
	defer release()
	defer h.Close()
	return io.Copy(writer, h.ArchiveReader())
}

func (r *Runner) Remove(ctx context.Context, id sandbox.Identity, rel string) error {
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return err
	}
	_, err := r.existing(ctx, id, fileops.Request{Op: fileops.Remove, Path: rel})
	return err
}
