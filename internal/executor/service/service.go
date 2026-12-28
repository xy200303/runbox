// Package service implements the stateless sandbox execution engine for runbox-exec.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/monitor"
	"github.com/xy200303/runbox/internal/shared/protocol"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	TenantMulti  = protocol.TenantMulti
	TenantSingle = protocol.TenantSingle
)

// WorkspaceLocator optionally resolves host-persisted workspace roots and UIDs
// when runboxd executes commands locally without Docker pool containers.
// When nil, Service operates in pure stateless container mode (runbox-exec).
type WorkspaceLocator func(ctx context.Context, c caller.Caller, create bool) (dir string, uid int, touch func(), err error)

// Options configures an execution Service instance.
type Options struct {
	TenantMode  string
	Subject     string
	Admission   *admission.Admission
	Files       *fileops.Pool
	Locator     WorkspaceLocator
	Deleter     func(ctx context.Context, key string) error
	SpaceLookup func(string) (sandbox.SpaceSpec, bool)
}

type workspaceRoot struct {
	ready chan struct{}
	uid   int
	err   error
}

type access struct {
	budget  admission.Budget
	dir     string
	uid     int
	wait    time.Duration
	release func()
}

// Service runs workspace commands, sessions, background jobs, terminals, and text edits.
type Service struct {
	ownerErrorAt    atomic.Int64
	history         monitor.Journal
	sessions        proc.SessionManager
	opts            config.Runner
	log             *slog.Logger
	files           *fileops.Pool
	ownsFiles       bool
	admission       *admission.Admission
	ownsAdmission   bool
	locator         WorkspaceLocator
	deleter         func(ctx context.Context, key string) error
	spaceLookup     func(string) (sandbox.SpaceSpec, bool)
	workspacesRoot  string
	roots           sync.Map
	work            *activities
	tenantMode      string
	subjectMu       sync.Mutex
	boundSubject    string
	gvisor          bool
	lastActivityNan atomic.Int64
}

var _ sandbox.Backend = (*Service)(nil)

// Open starts a sandbox execution Service.
func Open(opts config.Runner, mode Options, logger *slog.Logger) (*Service, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if mode.TenantMode == "" {
		mode.TenantMode = TenantMulti
	}
	if mode.TenantMode != TenantMulti && mode.TenantMode != TenantSingle {
		return nil, fmt.Errorf("invalid tenant mode %q: expected multi or single", mode.TenantMode)
	}
	if mode.Subject != "" && !sandbox.ValidKey(mode.Subject) {
		return nil, fmt.Errorf("invalid bound subject %q", mode.Subject)
	}
	if mode.TenantMode == TenantMulti && mode.Subject != "" {
		return nil, fmt.Errorf("multi-tenant executor cannot bind a fixed subject")
	}
	if logger == nil {
		logger = slog.Default()
	}
	gvisor := proc.IsGVisor()
	if err := proc.CheckCapabilities(opts.AllowMissingCapabilities, logger); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	if mode.Locator == nil {
		if err := os.MkdirAll(root, 0711); err != nil {
			return nil, fmt.Errorf("prepare root: %w", err)
		}
	}
	adm := mode.Admission
	ownsAdm := false
	if adm == nil {
		adm = admission.New(admission.Limits(opts.GatewayLimits()))
		ownsAdm = true
	}
	fp := mode.Files
	ownsFiles := false
	if fp == nil {
		fp = fileops.NewPool()
		ownsFiles = true
	}
	if mode.Locator == nil && os.Getenv("RUNBOX_SHARED_MOUNT") == "1" {
		fp.ResolveView = workspace.ContainerView
	}
	s := &Service{
		opts:           opts,
		log:            logger,
		files:          fp,
		ownsFiles:      ownsFiles,
		admission:      adm,
		ownsAdmission:  ownsAdm,
		locator:        mode.Locator,
		deleter:        mode.Deleter,
		spaceLookup:    mode.SpaceLookup,
		workspacesRoot: root,
		work:           newActivities(),
		tenantMode:     mode.TenantMode,
		boundSubject:   mode.Subject,
		gvisor:         gvisor,
	}
	s.lastActivityNan.Store(time.Now().UnixNano())
	return s, nil
}

func (s *Service) SetSpaceLookup(fn func(string) (sandbox.SpaceSpec, bool)) {
	s.spaceLookup = fn
}

func (s *Service) Enabled() bool                   { return s != nil }
func (s *Service) IsGVisor() bool                  { return s != nil && s.gvisor }
func (s *Service) TenantMode() string              { return s.tenantMode }
func (s *Service) Admission() *admission.Admission { return s.admission }
func (s *Service) FilesPool() *fileops.Pool        { return s.files }

func (s *Service) BoundSubject() string {
	s.subjectMu.Lock()
	defer s.subjectMu.Unlock()
	return s.boundSubject
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.ownsAdmission && s.admission != nil {
		s.admission.Close()
	}
	s.work.close()
	if s.ownsFiles && s.files != nil {
		s.files.Close()
	}
	return nil
}

func (s *Service) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(s.workspacesRoot)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", s.workspacesRoot)
	}
	return nil
}

func (s *Service) resolveSpace(ctx context.Context, group, namespace string) (sandbox.SpaceSpec, bool) {
	if sp, ok := caller.SpaceFromContext(ctx); ok {
		return sp, true
	}
	if s.spaceLookup != nil {
		if group != "" && group != "default" {
			if sp, ok := s.spaceLookup(group); ok {
				return sp, true
			}
		}
		if namespace != "" {
			return s.spaceLookup(namespace)
		}
	}
	return sandbox.SpaceSpec{}, false
}

func (s *Service) checkSingleTenant(key string) error {
	if s.tenantMode != TenantSingle {
		return nil
	}
	s.subjectMu.Lock()
	defer s.subjectMu.Unlock()
	if s.boundSubject == "" {
		s.boundSubject = key
		return nil
	}
	if s.boundSubject != key {
		return sandbox.Forbidden("workspace identity does not match single-tenant container")
	}
	return nil
}

func (s *Service) workspaceDir(key string) string {
	if s.locator == nil && s.tenantMode == TenantSingle {
		return s.workspacesRoot
	}
	return filepath.Join(s.workspacesRoot, key)
}

func (s *Service) effectiveStatelessUID(c caller.Caller) (int, error) {
	if !proc.CanDropPrivileges() {
		return 0, nil
	}
	uid := c.UID()
	if uid < s.opts.UIDMin || uid > s.opts.UIDMax {
		return 0, sandbox.Unauthorized("delegated UID is outside the configured pool")
	}
	return uid, nil
}

func (s *Service) adoptExistingStateless(c caller.Caller) error {
	uid, err := s.effectiveStatelessUID(c)
	if err != nil {
		return err
	}
	dir := s.workspaceDir(c.Key())
	if err := workspace.InitDesktopBind(dir, uid); err != nil {
		return err
	}
	if err := workspace.VerifyRoot(dir, uid); err != nil {
		return err
	}
	if s.tenantMode == TenantSingle {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) == 0 {
			return os.ErrNotExist
		}
	}
	s.roots.LoadOrStore(c.Key(), &workspaceRoot{uid: uid})
	return nil
}

func (s *Service) prepareStateless(c caller.Caller) (string, int, error) {
	if err := s.admission.CheckAllocation(s.workspacesRoot); err != nil {
		return "", 0, err
	}
	uid, err := s.effectiveStatelessUID(c)
	if err != nil {
		return "", 0, err
	}
	dir := s.workspaceDir(c.Key())
	if err := workspace.InitDesktopBind(dir, uid); err != nil {
		return "", 0, err
	}
	var fresh bool
	if s.tenantMode == TenantSingle {
		fresh, err = workspace.EnsureSingleRoot(dir, uid)
	} else {
		fresh, err = workspace.EnsureRoot(dir, uid)
	}
	if err != nil {
		if errors.Is(err, workspace.ErrOwner) {
			s.ownerErrorAt.Store(time.Now().UnixMilli())
		}
		return "", 0, sandbox.Internal("workspace initialization failed")
	}
	if fresh {
		if _, err = s.files.Do(s.work.ctx, dir, uid, fileops.Request{Op: fileops.Initialize}, nil); err != nil {
			if s.tenantMode == TenantMulti {
				_ = os.RemoveAll(dir)
			}
			return "", 0, err
		}
	}
	return dir, uid, nil
}

func (s *Service) acquire(ctx context.Context, c caller.Caller, create bool) (access, error) {
	key := c.Key()
	if s.locator == nil {
		if err := s.checkSingleTenant(key); err != nil {
			return access{}, err
		}
	}
	permit, err := s.admission.AcquireFor(ctx, key, c.Namespace())
	if err != nil {
		return access{}, err
	}
	if !s.work.pin(key) {
		permit.Release()
		return access{}, sandbox.Conflict("busy", "workspace is being removed or runner is shutting down")
	}
	s.lastActivityNan.Store(time.Now().UnixNano())

	if s.locator != nil {
		dir, uid, touch, locErr := s.locator(ctx, c, create)
		if locErr != nil {
			s.work.unpin(key)
			permit.Release()
			return access{}, locErr
		}
		return access{
			budget: permit.Budget,
			dir:    dir,
			uid:    uid,
			wait:   permit.Wait,
			release: func() {
				s.lastActivityNan.Store(time.Now().UnixNano())
				if touch != nil {
					touch()
				}
				s.work.unpin(key)
				permit.Release()
			},
		}, nil
	}

	if !create {
		if _, ok := s.roots.Load(key); !ok {
			if s.adoptExistingStateless(c) != nil {
				s.work.unpin(key)
				permit.Release()
				return access{}, sandbox.NotFound("workspace not found")
			}
		}
	}
	uid, err := s.statelessRootUID(ctx, c, create)
	if err != nil {
		s.work.unpin(key)
		permit.Release()
		return access{}, err
	}
	return access{
		budget: permit.Budget,
		dir:    s.workspaceDir(key),
		uid:    uid,
		wait:   permit.Wait,
		release: func() {
			s.lastActivityNan.Store(time.Now().UnixNano())
			s.work.unpin(key)
			permit.Release()
		},
	}, nil
}

func (s *Service) statelessRootUID(ctx context.Context, c caller.Caller, create bool) (int, error) {
	key := c.Key()
	value, loaded := s.roots.Load(key)
	if !loaded {
		if !create {
			return 0, sandbox.NotFound("workspace not found")
		}
		entry := &workspaceRoot{ready: make(chan struct{})}
		value, loaded = s.roots.LoadOrStore(key, entry)
		if !loaded {
			_, entry.uid, entry.err = s.prepareStateless(c)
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

func (s *Service) ActivitySnapshot() sandbox.ExecutorState {
	state := sandbox.ExecutorState{
		TenantMode:     s.tenantMode,
		BoundSubject:   s.BoundSubject(),
		GVisor:         s.gvisor,
		ActiveSessions: s.sessions.Count(),
	}
	if ts := s.lastActivityNan.Load(); ts > 0 {
		state.LastActivityUnixMilli = ts / int64(time.Millisecond)
	}
	s.work.mu.Lock()
	for _, n := range s.work.active {
		if n > 0 {
			state.ActiveOps += n
		}
	}
	s.work.mu.Unlock()

	s.work.jobsMu.Lock()
	s.work.trimLocked(time.Now())
	for _, j := range s.work.jobs {
		if j.snapshot().Status == "running" {
			state.RunningJobs++
		}
	}
	s.work.jobsMu.Unlock()
	return state
}

func (s *Service) EvictWorkspace(ctx context.Context, key string, uid int, force bool) error {
	if !sandbox.ValidKey(key) {
		return sandbox.BadRequest("invalid identity hash")
	}
	if force {
		s.sessions.CloseOwner(ctx, key)
		s.cancelJobsForOwner(key)
	}
	if !s.work.beginRemoval(key) {
		return sandbox.Conflict("busy", "workspace has active operations")
	}
	defer s.work.endRemoval(key, true)

	s.files.Drop(s.workspaceDir(key))
	if prev, ok := s.roots.LoadAndDelete(key); ok && uid == 0 {
		if entry, valid := prev.(*workspaceRoot); valid {
			uid = entry.uid
		}
	}
	if uid > 0 && proc.CanDropPrivileges() {
		if err := proc.ReapUID(uid); err != nil {
			return err
		}
	}
	return nil
}

// PinWorkspace counts concurrent pool requests so removal cannot race dispatch.
func (s *Service) PinWorkspace(key string) (func(), bool) {
	if !s.work.pin(key) {
		return nil, false
	}
	return func() { s.work.unpin(key) }, true
}

// BeginRemoval pins an identity exclusively for host-side workspace deletion or sweep.
func (s *Service) BeginRemoval(ctx context.Context, key string, force bool) (func(removed bool), bool) {
	if force {
		s.sessions.CloseOwner(ctx, key)
		s.cancelJobsForOwner(key)
	}
	if !s.work.beginRemoval(key) {
		return nil, false
	}
	return func(removed bool) {
		s.work.endRemoval(key, removed)
	}, true
}

func (s *Service) Measurements(cursor uint64) monitor.Sample {
	sample := s.history.Since(cursor)
	_, sample.Active = s.admission.Occupancy()
	sample.Usage = admission.Container()
	if at := s.ownerErrorAt.Load(); at > 0 {
		sample.OwnerErrorAt = time.UnixMilli(at).UTC()
	}
	return sample
}
func (s *Service) History() monitor.Sample { return s.history.Since(0) }
