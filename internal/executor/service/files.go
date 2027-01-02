package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (s *Service) DeleteWorkspace(ctx context.Context, id sandbox.Identity) error {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return err
	}
	key := c.Key()
	if !s.work.beginRemoval(key) {
		return sandbox.Conflict("busy", "workspace has active operations")
	}
	removed := false
	defer func() { s.work.endRemoval(key, removed) }()

	if s.deleter != nil {
		if err := s.deleter(ctx, key); err != nil {
			return sandbox.Internal("workspace cleanup failed")
		}
		removed = true
		return nil
	}

	dir := s.workspaceDir(key)
	s.files.Drop(dir)
	var uid int
	if prev, ok := s.roots.LoadAndDelete(key); ok {
		if entry, valid := prev.(*workspaceRoot); valid {
			uid = entry.uid
		}
	}
	if uid > 0 && proc.CanDropPrivileges() {
		if err := proc.ReapUID(uid); err != nil {
			return sandbox.Internal("workspace cleanup failed")
		}
	}
	if s.tenantMode == TenantMulti {
		if err := os.RemoveAll(dir); err != nil {
			return sandbox.Internal("workspace cleanup failed")
		}
	}
	removed = true
	return nil
}

func (s *Service) SaveFile(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (string, error) {
	_, err := s.WritePath(ctx, id, name, reader, size)
	if err != nil {
		return "", err
	}
	return name, nil
}

func (s *Service) WritePath(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (bool, error) {
	if _, err := sandbox.NormalizeRel(name); err != nil {
		return false, err
	}
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return false, err
	}
	if reader == nil {
		return false, sandbox.BadRequest("missing upload reader")
	}
	limit := s.opts.MaxUploadBytes
	if sp, ok := s.resolveSpace(ctx, c.Group(), c.Namespace()); ok && sp.MaxUploadBytes > 0 {
		limit = sp.MaxUploadBytes
	}
	if c.TransferLimit() > 0 {
		limit = min(limit, c.TransferLimit())
	}
	if size > limit {
		return false, sandbox.TooLarge(fmt.Sprintf("file exceeds the %d byte upload limit", limit))
	}
	// A signed Admin upload may create a file, never recreate a deleted workspace.
	use, err := s.acquire(ctx, c, !c.CreateOnly())
	if err != nil {
		return false, err
	}
	defer use.release()
	limit = use.budget.Upload(limit)
	if size > limit {
		return false, sandbox.TooLarge("file exceeds upload policy")
	}
	result, err := s.files.Do(ctx, use.dir, use.uid, fileops.Request{Op: fileops.Put, Path: name, Limit: limit, Restricted: c.TransferLimit() > 0, CreateOnly: c.CreateOnly()}, reader)
	return result.Created, err
}

func (s *Service) openExisting(ctx context.Context, id sandbox.Identity, req fileops.Request) (*fileops.Handle, func(), error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	use, err := s.acquire(ctx, c, false)
	if err != nil {
		return nil, nil, err
	}
	if req.Op == fileops.Get && c.TransferLimit() > 0 {
		req.Restricted = true
		req.Limit = c.TransferLimit()
	}
	if req.Op == fileops.ReadText && use.budget.StdoutBytes > 0 {
		if req.Query.MaxBytes <= 0 || req.Query.MaxBytes > use.budget.StdoutBytes {
			req.Query.MaxBytes = use.budget.StdoutBytes
		}
	}
	h, err := s.files.Start(ctx, use.dir, use.uid, req, nil)
	if err != nil {
		use.release()
		return nil, nil, err
	}
	return h, use.release, nil
}

func (s *Service) existing(ctx context.Context, id sandbox.Identity, req fileops.Request) (fileops.Result, error) {
	h, release, err := s.openExisting(ctx, id, req)
	if err != nil {
		return fileops.Result{}, err
	}
	defer release()
	return h.Result, h.Close()
}

func (s *Service) OpenPath(ctx context.Context, id sandbox.Identity, rel string) (io.ReadCloser, string, error) {
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return nil, "", err
	}
	h, release, err := s.openExisting(ctx, id, fileops.Request{Op: fileops.Get, Path: rel})
	if err != nil {
		return nil, "", err
	}
	return h.Download(release), path.Base(rel), nil
}

func (s *Service) List(ctx context.Context, id sandbox.Identity, rel string) ([]sandbox.ListEntry, error) {
	result, err := s.existing(ctx, id, fileops.Request{Op: fileops.List, Path: rel})
	return result.Entries, err
}

func (s *Service) Archive(ctx context.Context, id sandbox.Identity, paths []string, writer io.Writer) (int64, error) {
	h, release, err := s.openExisting(ctx, id, fileops.Request{Op: fileops.Archive, Paths: paths, Limit: s.opts.MaxBatchBytes, MaxFiles: s.opts.MaxBatchFiles})
	if err != nil {
		return 0, err
	}
	defer release()
	defer h.Close()
	return io.Copy(writer, h.ArchiveReader())
}

func (s *Service) Remove(ctx context.Context, id sandbox.Identity, rel string) error {
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return err
	}
	_, err := s.existing(ctx, id, fileops.Request{Op: fileops.Remove, Path: rel})
	return err
}

func (s *Service) ReadText(ctx context.Context, id sandbox.Identity, rel string, q sandbox.TextRange) (workspace.TextPage, error) {
	if q.MaxTokens < 0 || q.MaxLines < 0 {
		return workspace.TextPage{}, sandbox.BadRequest("max_lines and max_tokens must be nonnegative")
	}
	bounds := workspace.TextRange{StartLine: q.StartLine, EndLine: q.EndLine, Offset: q.Offset, MaxBytes: s.opts.MaxStdoutBytes}
	result, err := s.existing(ctx, id, fileops.Request{Op: fileops.ReadText, Path: rel, Query: bounds, Limit: min(s.opts.MaxUploadBytes, workspace.MaxTextBytes)})
	if err != nil {
		return workspace.TextPage{}, err
	}
	return limitTextPage(result.Page, q)
}

func (s *Service) ChangeText(ctx context.Context, id sandbox.Identity, rel string, change workspace.TextChange) (bool, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return false, err
	}
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return false, err
	}
	use, err := s.acquire(ctx, c, true)
	if err != nil {
		return false, err
	}
	defer use.release()
	result, err := s.files.Do(ctx, use.dir, use.uid, fileops.Request{Op: fileops.ChangeText, Path: rel, Change: change, Limit: min(use.budget.Upload(s.opts.MaxUploadBytes), workspace.MaxTextBytes)}, nil)
	return result.Created, err
}
