package runner

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

// WorkspacesDir returns the host directory containing all persistent identity folders.
func (r *Runner) WorkspacesDir() string {
	return r.workspacesRoot
}

// HostIdentity holds resolved host storage metadata for container pool dispatch.
type HostIdentity struct {
	Key       string
	Namespace string
	Dir       string
	UID       int
	Budget    resource.Budget
}

// PrepareHostIdentity resolves an identity to its host workspace directory,
// persistent UID and effective policy budget. When create is false, missing
// workspaces return 404 without allocating a UID or booting a container.
func (r *Runner) PrepareHostIdentity(ctx context.Context, id sandbox.Identity, create bool) (HostIdentity, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return HostIdentity{}, err
	}
	key := caller.Key()
	budget := r.admission.EffectiveBudget(key, caller.Namespace())
	if !create {
		if _, ok := r.roots.Load(key); !ok {
			return HostIdentity{}, sandbox.NotFound("workspace not found")
		}
	}
	if _, err := r.rootUID(ctx, caller, create, ""); err != nil {
		return HostIdentity{}, err
	}
	uid := r.opts.UIDMin
	if r.identities != nil {
		if assigned, ok := r.identities.Lookup(key); ok && assigned > 0 {
			uid = assigned
		}
	}
	if r.identities != nil {
		r.identities.Touch(key)
	}
	return HostIdentity{
		Key:       key,
		Namespace: caller.Namespace(),
		Dir:       r.workspace(key),
		UID:       uid,
		Budget:    budget,
	}, nil
}

// TouchIdentity updates the last-seen timestamp of a workspace after container activity.
func (r *Runner) TouchIdentity(key string) {
	if r != nil && r.identities != nil {
		r.identities.Touch(key)
	}
}

// AllocateEphemeralUID returns a valid sandbox UID for a stateless one-shot container.
func (r *Runner) AllocateEphemeralUID() int {
	if r == nil || r.opts.UIDMax <= r.opts.UIDMin {
		return 20000
	}
	return r.opts.UIDMax
}

// ExportWorkspaceTar streams a gzipped tar archive of one idle workspace and
// optionally removes local state once the caller confirms transfer completion.
func (r *Runner) ExportWorkspaceTar(ctx context.Context, key string, out io.Writer) (int64, func() error, error) {
	if !sandbox.ValidKey(key) {
		return 0, nil, sandbox.BadRequest("invalid identity hash")
	}
	if !r.work.beginRemoval(key) {
		return 0, nil, sandbox.Conflict("busy", "workspace has active operations")
	}
	dir := r.workspace(key)
	if _, err := os.Lstat(dir); err != nil {
		r.work.endRemoval(key, false)
		if os.IsNotExist(err) {
			return 0, nil, sandbox.NotFound("workspace not found")
		}
		return 0, nil, err
	}
	r.files.Drop(dir)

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
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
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
		if !info.Mode().IsRegular() {
			return nil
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
		r.work.endRemoval(key, false)
		return cw.n, nil, err
	}

	commitDelete := func() error {
		err := r.cleanup(key)
		r.work.endRemoval(key, err == nil)
		return err
	}
	return cw.n, commitDelete, nil
}

// AbortExport releases a workspace pin if a migration failed after ExportWorkspaceTar.
func (r *Runner) AbortExport(key string) {
	r.work.endRemoval(key, false)
}

// ImportWorkspaceTar unpacks a migrated workspace archive safely inside an
// OpenRoot boundary under the destination host's assigned UID.
func (r *Runner) ImportWorkspaceTar(ctx context.Context, key, namespace string, in io.Reader) (int64, error) {
	delegated, err := resolveDelegatedForImport(ctx, key, namespace)
	if err != nil {
		return 0, err
	}
	caller, err := resolve(delegated, sandbox.Identity{Namespace: namespace})
	if err != nil {
		return 0, err
	}
	uid, err := r.identities.Assign(caller)
	if err != nil {
		return 0, err
	}
	diskUID := uid
	if !executor.CanDropPrivileges() {
		diskUID = 0
	}
	dir := r.workspace(key)
	fresh, err := workspace.EnsureRoot(dir, diskUID)
	if err != nil {
		return 0, err
	}
	if fresh {
		if _, err := r.files.Do(r.work.ctx, dir, diskUID, fileops.Request{Op: fileops.Initialize}, nil); err != nil {
			_ = os.RemoveAll(dir)
			return 0, err
		}
	}
	r.roots.Store(key, &workspaceRoot{uid: diskUID})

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
				_ = os.Lchown(filepath.Join(dir, filepath.FromSlash(norm)), diskUID, diskUID)
			}
		}
	}
	r.identities.Touch(key)
	return total, nil
}

func resolveDelegatedForImport(ctx context.Context, key, namespace string) (context.Context, error) {
	if !sandbox.ValidKey(key) || (namespace != "" && !sandbox.ValidNamespace(namespace)) {
		return nil, sandbox.BadRequest("invalid workspace identity for import")
	}
	return withVerifiedImport(ctx, key, namespace)
}

type byteCounter struct {
	w io.Writer
	n int64
}

func (b *byteCounter) Write(p []byte) (int, error) {
	n, err := b.w.Write(p)
	b.n += int64(n)
	return n, err
}

func mkdirAllInRoot(root *os.Root, rel string, uid int) error {
	parts := strings.Split(rel, "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		if err := root.Mkdir(cur, 0700); err != nil && !os.IsExist(err) {
			return fmt.Errorf("mkdir %s: %w", cur, err)
		}
		if uid > 0 {
			_ = os.Lchown(filepath.Join(root.Name(), filepath.FromSlash(cur)), uid, uid)
		}
	}
	return nil
}
