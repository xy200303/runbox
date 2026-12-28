package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Only the affected subject is fenced. No activity or goroutine is held
// between the data stream and the controller's decision.
type migrationMarker struct {
	ID        string
	Receiving bool
	Stage     string
}

func migrationBusy() error                      { return sandbox.Conflict("busy", "workspace is busy or migrating") }
func (s *Service) moving(key string) bool       { _, ok := s.migrations.Load(key); return ok }
func (s *Service) markerPath(key string) string { return filepath.Join(s.stateRoot, "migrations", key) }
func (s *Service) loadMigrations() error {
	dir := s.markerPath("")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		b, err := os.ReadFile(s.markerPath(e.Name()))
		if err != nil {
			return err
		}
		var m migrationMarker
		if !sandbox.ValidKey(e.Name()) || json.Unmarshal(b, &m) != nil || !sandbox.ValidNamespace(m.ID) {
			return fmt.Errorf("invalid migration marker %q", e.Name())
		}
		if m.Receiving {
			expected := filepath.Join(filepath.Dir(s.workspacePath(e.Name())), ".incoming", e.Name()+"-"+m.ID)
			if m.Stage != expected {
				// A crash after releasing a custom UID can leave only the marker.
				if _, assigned := s.identities.Lookup(e.Name()); assigned {
					return fmt.Errorf("invalid staging path for %s", e.Name())
				}
				m.Stage = expected
			}
		}
		s.migrations.Store(e.Name(), m)
	}
	return nil
}

func (s *Service) fence(key string, marker migrationMarker) error {
	path := s.markerPath(key)
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(marker), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	s.migrations.Store(key, marker)
	return nil
}

func (s *Service) unfence(key string) error {
	if err := os.Remove(s.markerPath(key)); err != nil && !os.IsNotExist(err) {
		return err
	}
	s.migrations.Delete(key)
	return nil
}

func (s *Service) beginMove(ctx context.Context, x contract.Migration) (func(bool), error) {
	if !sandbox.ValidKey(x.Subject) || !sandbox.ValidNamespace(x.ID) {
		return nil, sandbox.BadRequest("invalid migration")
	}
	end, ok := s.exec.BeginRemoval(ctx, x.Subject, false)
	if !ok {
		return nil, migrationBusy()
	}
	return end, nil
}

func (s *Service) ExportWorkspaceTar(ctx context.Context, x contract.Migration, out io.Writer, evict func() error) (n int64, err error) {
	key := x.Subject
	end, err := s.beginMove(ctx, x)
	if err != nil {
		return 0, err
	}
	defer end(false)
	if s.moving(key) {
		return 0, migrationBusy()
	}
	dir := s.workspacePath(key)
	if _, err := os.Lstat(dir); err != nil {
		if os.IsNotExist(err) {
			return 0, sandbox.NotFound("workspace not found")
		}
		return 0, err
	}
	if evict != nil {
		if err := evict(); err != nil {
			return 0, err
		}
	}
	if err := s.fence(key, migrationMarker{ID: x.ID}); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.unfence(key))
		}
	}()
	s.files.Drop(dir)
	cw := &byteCounter{w: out}
	gz := gzip.NewWriter(cw)
	tw := tar.NewWriter(gz)
	walkErr := filepath.WalkDir(dir, func(curr string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(dir, curr)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(curr)
		if err != nil {
			return err
		}
		if workspace.ManagedMetadata(rel, info) || workspace.RegisteredLink(dir, rel, info) {
			return nil
		}
		// A successful move retires the source. Never silently omit an
		// entry the receiving workspace cannot restore.
		if !info.IsDir() && !info.Mode().IsRegular() {
			return sandbox.Conflict("unsupported_entry", "workspace migration supports regular files and directories only")
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		hdr.Uid, hdr.Gid = 0, 0
		if info.IsDir() {
			hdr.Name = strings.TrimRight(rel, "/") + "/"
			hdr.Mode = 0700
			return tw.WriteHeader(hdr)
		}
		f, err := os.Open(curr)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = io.CopyN(tw, f, info.Size())
		return err
	})
	closeErr := errors.Join(tw.Close(), gz.Close())
	if err := errors.Join(walkErr, closeErr); err != nil {
		return cw.n, err
	}
	return cw.n, ctx.Err()
}

func (s *Service) ImportWorkspaceTar(ctx context.Context, x contract.Migration, in io.Reader) (n int64, err error) {
	key, namespace := x.Subject, x.Namespace
	end, err := s.beginMove(ctx, x)
	if err != nil {
		return 0, err
	}
	defer end(false)
	if s.moving(key) {
		return 0, migrationBusy()
	}
	delegated, err := caller.WithVerifiedGroup(ctx, key, x.Group, namespace, 0)
	if err != nil {
		return 0, err
	}
	c, err := caller.ResolveContext(delegated, sandbox.Identity{Namespace: namespace})
	if err != nil {
		return 0, err
	}
	base := s.workspacesRoot
	if sp, ok := s.ResolveSpaceSpec(ctx, x.Group, namespace); ok {
		if customDir := s.ResolveSpaceRoot(sp); customDir != "" {
			if err := os.MkdirAll(customDir, 0711); err != nil {
				return 0, err
			}
			base = customDir
			c = c.WithWorkspaceDir(customDir)
		}
	}
	if _, ok := s.identities.Lookup(key); ok {
		return 0, sandbox.Conflict("target_exists", "target identity already exists")
	}
	live := filepath.Join(base, key)
	if _, err := os.Lstat(live); !os.IsNotExist(err) {
		return 0, sandbox.Conflict("target_exists", "target workspace already exists")
	}
	staging := filepath.Join(base, ".incoming")
	// The file helper changes to the assigned UID before entering its private root.
	if err := os.MkdirAll(staging, 0711); err != nil {
		return 0, err
	}
	dir := filepath.Join(staging, key+"-"+x.ID)
	marker := migrationMarker{ID: x.ID, Receiving: true, Stage: dir}
	if err := s.fence(key, marker); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.abortMigration(key, marker))
		}
	}()
	uid, err := s.identities.Assign(c)
	if err != nil {
		return 0, err
	}
	if !proc.CanDropPrivileges() {
		uid = 0
	}
	fresh, err := workspace.EnsureRoot(dir, uid)
	if err != nil {
		return 0, err
	}
	if !fresh {
		return 0, migrationBusy()
	}
	if _, err := s.files.Do(ctx, dir, uid, fileops.Request{Op: fileops.Initialize}, nil); err != nil {
		return 0, err
	}
	defer s.files.Drop(dir)
	return extractWorkspace(ctx, in, dir, uid)
}

func extractWorkspace(ctx context.Context, in io.Reader, dir string, diskUID int) (int64, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	gz, err := gzip.NewReader(in)
	if err != nil {
		return 0, sandbox.BadRequest("invalid gzip workspace stream")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return total, sandbox.BadRequest("corrupt workspace tar stream")
		}
		clean := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, "./"), "/")
		if clean == "" {
			continue
		}
		norm, normErr := sandbox.NormalizeRel(clean)
		if normErr != nil {
			return total, normErr
		}
		if workspace.Reserved(norm) {
			return total, sandbox.BadRequest("invalid workspace metadata")
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := mkdirAllInRoot(root, norm, diskUID); err != nil {
				return total, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if parent := filepath.ToSlash(filepath.Dir(norm)); parent != "." && parent != "" {
				if err := mkdirAllInRoot(root, parent, diskUID); err != nil {
					return total, err
				}
			}
			mode := os.FileMode(hdr.Mode) & 0777
			if mode == 0 {
				mode = 0600
			}
			f, err := root.OpenFile(norm, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return total, err
			}
			n, copyErr := io.Copy(f, io.LimitReader(tr, max(0, hdr.Size)))
			closeErr := f.Close()
			total += n
			if err := errors.Join(copyErr, closeErr); err != nil {
				return total, err
			}
			if diskUID > 0 {
				if err := os.Lchown(filepath.Join(dir, filepath.FromSlash(norm)), diskUID, diskUID); err != nil {
					return total, err
				}
			}
		default:
			return total, sandbox.BadRequest("unsupported workspace archive entry")
		}
	}
	// tar EOF precedes the gzip checksum and possibly the HTTP stream error.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return total, sandbox.BadRequest("incomplete workspace stream")
	}
	return total, ctx.Err()
}

func (s *Service) abortMigration(key string, m migrationMarker) error {
	if m.Receiving {
		if err := os.RemoveAll(m.Stage); err != nil {
			return err
		}
		if err := s.identities.Release(key, func(int) error { return nil }); err != nil {
			return err
		}
	}
	return s.unfence(key)
}

// FinishMigration is retried after timeouts. Never act on a later move.
func (s *Service) FinishMigration(ctx context.Context, x contract.Migration, action string) error {
	key := x.Subject
	end, err := s.beginMove(ctx, x)
	if err != nil {
		return err
	}
	removed := false
	defer func() { end(removed) }()
	v, ok := s.migrations.Load(key)
	if !ok {
		if action == "activate" {
			if _, exists := s.roots.Load(key); !exists {
				return sandbox.NotFound("missing staged workspace")
			}
		}
		return nil
	}
	m := v.(migrationMarker)
	if m.ID != x.ID {
		return migrationBusy()
	}
	switch {
	case action == "abort":
		return s.abortMigration(key, m)
	case action == "retire" && !m.Receiving:
		if err := s.removeWorkspace(key); err != nil {
			return err
		}
		removed = true
	case action == "activate" && m.Receiving:
		uid, ok := s.identities.Lookup(key)
		if !ok {
			return sandbox.NotFound("missing staged identity")
		}
		if !proc.CanDropPrivileges() {
			uid = 0
		}
		live := s.workspacePath(key)
		if _, err := os.Lstat(live); os.IsNotExist(err) {
			if err := os.Rename(m.Stage, live); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if _, err := os.Lstat(m.Stage); !os.IsNotExist(err) {
			return migrationBusy()
		}
		if err := workspace.VerifyRoot(live, uid); err != nil {
			return err
		}
		s.roots.Store(key, &workspaceRoot{uid: uid})
		s.identities.Touch(key)
	default:
		return sandbox.Conflict("migration_phase", "invalid migration decision")
	}
	return s.unfence(key)
}
