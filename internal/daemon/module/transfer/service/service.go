// Package service manages host bare-disk workspaces, presigned transfers, tar migration streams, and sweeps.
package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	assetscontract "github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	execservice "github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/monitor"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type workspaceRoot struct {
	ready chan struct{}
	uid   int
	err   error
}

type Options struct {
	Assets      assetscontract.Views
	Runner      config.Runner
	VolumeID    string
	PingState   func(context.Context) error
	Identities  authcontract.IdentityDirectory
	Admission   *admission.Admission
	Cache       cache.Cache
	SpaceLookup func(string) (sandbox.SpaceSpec, bool)
	Logger      *slog.Logger
}

type Service struct {
	assets         assetscontract.Views
	opts           config.Runner
	volumeID       string
	pingState      func(context.Context) error
	identities     authcontract.IdentityDirectory
	admission      *admission.Admission
	cache          cache.Cache
	spaceLookup    func(string) (sandbox.SpaceSpec, bool)
	files          *fileops.Pool
	exec           *execservice.Service
	log            *slog.Logger
	root           string
	workspacesRoot string
	stateRoot      string
	roots          sync.Map
	migrations     sync.Map // subject -> migrationMarker, persisted across node restarts
	transferKey    []byte
}

var _ contract.WorkspaceHost = (*Service)(nil)

func Open(opts Options) (*Service, error) {
	if err := opts.Runner.Validate(); err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	root, err := filepath.Abs(opts.Runner.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	fp := fileops.NewPool()
	s := &Service{
		assets:         opts.Assets,
		opts:           opts.Runner,
		volumeID:       opts.VolumeID,
		pingState:      opts.PingState,
		identities:     opts.Identities,
		admission:      opts.Admission,
		cache:          opts.Cache,
		spaceLookup:    opts.SpaceLookup,
		files:          fp,
		log:            logger,
		root:           root,
		workspacesRoot: filepath.Join(root, "workspaces"),
		stateRoot:      filepath.Join(root, "state"),
		transferKey:    []byte(rand.Text() + rand.Text()),
	}
	if opts.Assets != nil && opts.Identities != nil {
		fp.ResolveView = func(dir string) (workspace.View, error) {
			key := filepath.Base(dir)
			if !sandbox.ValidKey(key) {
				return workspace.View{}, sandbox.Forbidden("invalid workspace")
			}
			v, err := opts.Assets.View(opts.Identities.LookupGroup(key))
			if err == nil && len(v.Targets) > 0 {
				err = v.CheckConflicts(dir)
			}
			return v, err
		}
	}
	execSvc, err := execservice.Open(opts.Runner, execservice.Options{
		TenantMode:  execservice.TenantMulti,
		Admission:   opts.Admission,
		Files:       fp,
		Locator:     s.locateWorkspace,
		Deleter:     s.cleanup,
		SpaceLookup: opts.SpaceLookup,
	}, logger)
	if err != nil {
		fp.Close()
		return nil, err
	}
	s.exec = execSvc
	if err := s.loadMigrations(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.verifyWorkspaces(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) SetSpaceLookup(fn func(string) (sandbox.SpaceSpec, bool)) {
	s.spaceLookup = fn
	if s.exec != nil {
		s.exec.SetSpaceLookup(fn)
	}
}

func (s *Service) Executor() *execservice.Service { return s.exec }
func (s *Service) VolumeID() string               { return s.volumeID }
func (s *Service) WorkspacesDir() string          { return s.workspacesRoot }

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.exec != nil {
		_ = s.exec.Close()
	}
	if s.files != nil {
		s.files.Close()
	}
	return nil
}

func (s *Service) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, dir := range []string{s.root, s.workspacesRoot, s.stateRoot} {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
	}
	probe, err := os.CreateTemp(s.stateRoot, ".ready-*")
	if err != nil {
		return fmt.Errorf("state directory is not writable: %w", err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	if removeErr != nil {
		return removeErr
	}
	if s.pingState != nil {
		return s.pingState(ctx)
	}
	return nil
}

func (s *Service) WritePath(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (bool, error) {
	return s.exec.WritePath(ctx, id, name, reader, size)
}

func (s *Service) OpenPath(ctx context.Context, id sandbox.Identity, rel string) (io.ReadCloser, string, error) {
	return s.exec.OpenPath(ctx, id, rel)
}

func (s *Service) Archive(ctx context.Context, id sandbox.Identity, paths []string, writer io.Writer) (int64, error) {
	return s.exec.Archive(ctx, id, paths, writer)
}

func (s *Service) DeleteWorkspace(ctx context.Context, id sandbox.Identity) error {
	return s.exec.DeleteWorkspace(ctx, id)
}

func (s *Service) Tasks(allows func(string) bool) []sandbox.TaskInfo {
	return s.exec.Tasks(allows)
}

func (s *Service) TasksScoped(allows func(group, namespace string) bool) []sandbox.TaskInfo {
	return s.exec.TasksScoped(allows)
}

func (s *Service) StopTask(ctx context.Context, id string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error) {
	return s.exec.StopTask(ctx, id, allows)
}

func (s *Service) History() monitor.Sample { return s.exec.History() }
