package service

import (
	"context"
	"fmt"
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

func HasDedicatedSpacePool(sp sandbox.SpaceSpec) bool {
	name := strings.TrimSpace(sp.Name)
	return name != "" && name != "default"
}

func (s *Service) ResolveSpaceSpec(ctx context.Context, group, namespace string) (sandbox.SpaceSpec, bool) {
	if sp, ok := caller.SpaceFromContext(ctx); ok {
		return sp, true
	}
	if s.spaceLookup != nil {
		if group != "" && group != "default" {
			if sp, ok := s.spaceLookup(group); ok {
				return sp, true
			}
		}
		if namespace != "" && namespace != "default" {
			return s.spaceLookup(namespace)
		}
	}
	return sandbox.SpaceSpec{}, false
}

func (s *Service) ResolveSpaceRoot(sp sandbox.SpaceSpec) string {
	if !HasDedicatedSpacePool(sp) {
		return ""
	}
	if raw := strings.TrimSpace(sp.WorkspaceDir); raw != "" {
		if filepath.IsAbs(raw) {
			return filepath.Clean(raw)
		}
		return filepath.Join(s.root, raw)
	}
	name := strings.TrimSpace(sp.Name)
	legacyPath := filepath.Join(s.root, "spaces", name)
	if info, err := os.Stat(legacyPath); err == nil && info.IsDir() {
		return legacyPath
	}
	return filepath.Join(s.root, "groups", name)
}

func (s *Service) workspacePath(key string) string {
	if s.identities != nil {
		if customRoot := s.identities.LookupDir(key); customRoot != "" {
			return filepath.Join(customRoot, key)
		}
	}
	return filepath.Join(s.workspacesRoot, key)
}

func (s *Service) verifyWorkspaces() error {
	entries, err := os.ReadDir(s.workspacesRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".incoming" && entry.IsDir() {
			continue
		}
		uid, ok := s.identities.Lookup(entry.Name())
		if !ok || !entry.IsDir() || s.identities.LookupDir(entry.Name()) != "" {
			return fmt.Errorf("unmapped or invalid workspace on volume")
		}
		if !proc.CanDropPrivileges() {
			uid = 0
		}
		if err := workspace.VerifyRoot(s.workspacePath(entry.Name()), uid); err != nil {
			return err
		}
		s.roots.Store(entry.Name(), &workspaceRoot{uid: uid})
	}
	for key, uid := range s.identities.CustomWorkspaces() {
		dir := s.workspacePath(key)
		if _, statErr := os.Lstat(dir); os.IsNotExist(statErr) {
			continue
		}
		diskUID := uid
		if !proc.CanDropPrivileges() {
			diskUID = 0
		}
		if err := workspace.VerifyRoot(dir, diskUID); err != nil {
			return err
		}
		s.roots.Store(key, &workspaceRoot{uid: diskUID})
	}
	return nil
}

func (s *Service) prepare(c caller.Caller) (string, int, error) {
	allocRoot := s.workspacesRoot
	if customDir := c.WorkspaceDir(); customDir != "" {
		if err := os.MkdirAll(customDir, 0711); err != nil {
			return "", 0, sandbox.Internal("space workspace directory initialization failed")
		}
		allocRoot = customDir
	}
	if err := s.admission.CheckAllocation(allocRoot); err != nil {
		return "", 0, err
	}
	uid, err := s.identities.Assign(c)
	if err != nil {
		return "", 0, err
	}
	if !proc.CanDropPrivileges() {
		uid = 0
	}
	dir := s.workspacePath(c.Key())
	fresh, err := workspace.EnsureRoot(dir, uid)
	if err != nil {
		return "", 0, sandbox.Internal("workspace initialization failed")
	}
	if fresh {
		if _, err = s.files.Do(context.Background(), dir, uid, fileops.Request{Op: fileops.Initialize}, nil); err != nil {
			_ = os.RemoveAll(dir)
			return "", 0, err
		}
	}
	s.identities.Touch(c.Key())
	return dir, uid, nil
}

func (s *Service) rootUID(ctx context.Context, c caller.Caller, create bool) (int, error) {
	if c.WorkspaceDir() == "" {
		if sp, ok := s.ResolveSpaceSpec(ctx, c.Group(), c.Namespace()); ok {
			if customDir := s.ResolveSpaceRoot(sp); customDir != "" {
				c = c.WithWorkspaceDir(customDir)
			}
		}
	}
	key := c.Key()
	value, loaded := s.roots.Load(key)
	if !loaded {
		if !create {
			return 0, sandbox.NotFound("workspace not found")
		}
		entry := &workspaceRoot{ready: make(chan struct{})}
		value, loaded = s.roots.LoadOrStore(key, entry)
		if !loaded {
			_, entry.uid, entry.err = s.prepare(c)
			if entry.err != nil {
				s.roots.CompareAndDelete(key, entry)
			}
			close(entry.ready)
		}
	}
	entry := value.(*workspaceRoot)
	if entry.ready != nil {
		select {
		case <-ctx.Done():
			return 0, sandbox.NewError(408, "canceled", "request canceled")
		case <-entry.ready:
		}
	}
	return entry.uid, entry.err
}

func (s *Service) locateWorkspace(ctx context.Context, c caller.Caller, create bool) (string, int, func(), error) {
	key := c.Key()
	if s.moving(key) {
		return "", 0, nil, migrationBusy()
	}
	if !create && s.assets != nil {
		v, err := s.assets.View(c.Group())
		if err != nil {
			return "", 0, nil, err
		}
		create = len(v.Targets) > 0
	}
	if !create {
		if _, ok := s.roots.Load(key); !ok {
			return "", 0, nil, sandbox.NotFound("workspace not found")
		}
	}
	uid, err := s.rootUID(ctx, c, create)
	if err != nil {
		return "", 0, nil, err
	}
	return s.workspacePath(key), uid, func() {
		if s.identities != nil {
			s.identities.Touch(key)
		}
	}, nil
}

func (s *Service) PrepareHostIdentity(ctx context.Context, id sandbox.Identity, create bool) (contract.HostIdentity, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return contract.HostIdentity{}, err
	}
	key := c.Key()
	release, ok := s.exec.PinWorkspace(key)
	if !ok {
		return contract.HostIdentity{}, migrationBusy()
	}
	success := false
	defer func() {
		if !success {
			release()
		}
	}()
	if s.moving(key) {
		return contract.HostIdentity{}, migrationBusy()
	}
	budget := s.admission.EffectiveBudget(key, c.Namespace())
	if !create && s.assets != nil {
		v, err := s.assets.View(c.Group())
		if err != nil {
			return contract.HostIdentity{}, err
		}
		create = len(v.Targets) > 0
	}
	if !create {
		if _, ok := s.roots.Load(key); !ok {
			return contract.HostIdentity{}, sandbox.NotFound("workspace not found")
		}
	}
	var spaceRoot string
	if sp, ok := s.ResolveSpaceSpec(ctx, c.Group(), c.Namespace()); ok {
		spaceRoot = s.ResolveSpaceRoot(sp)
		if spaceRoot != "" {
			c = c.WithWorkspaceDir(spaceRoot)
		}
	}
	if _, err := s.rootUID(ctx, c, create); err != nil {
		return contract.HostIdentity{}, err
	}
	if spaceRoot == "" && s.identities != nil {
		spaceRoot = s.identities.LookupDir(key)
	}
	if spaceRoot == "" {
		spaceRoot = s.workspacesRoot
	}
	uid := s.opts.UIDMin
	if s.identities != nil {
		if assigned, ok := s.identities.Lookup(key); ok && assigned > 0 {
			uid = assigned
		}
	}
	if s.identities != nil {
		s.identities.Touch(key)
	}
	success = true
	return contract.HostIdentity{
		Release:   release,
		Key:       key,
		Group:     c.EffectiveGroup(),
		Namespace: c.Namespace(),
		Dir:       s.workspacePath(key),
		SpaceRoot: spaceRoot,
		UID:       uid,
		Budget:    budget,
	}, nil
}

func (s *Service) TouchIdentity(key string) {
	if s != nil && s.identities != nil {
		s.identities.Touch(key)
	}
}

func (s *Service) AllocateEphemeralUID() int {
	if s == nil || s.opts.UIDMax <= s.opts.UIDMin {
		return 20000
	}
	return s.opts.UIDMax
}
