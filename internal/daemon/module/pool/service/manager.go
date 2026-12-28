package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	assetscontract "github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	"github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type SpacePoolSpec = contract.SpacePoolSpec
type DispatchRequest = contract.DispatchRequest

type containerOverrides struct {
	group    string
	image    string
	cpus     float64
	memoryMB int64
	pids     int64
}

type instance struct {
	image, runtime string
	observation    observation
	id             string
	dockerID       string
	tier           string
	poolKey        string
	tenantMode     string
	subject        string
	oneShot        bool
	socketDir      string
	socketPath     string
	tempWorkspace  string
	transport      *http.Transport
	controlClient  *http.Client
	probeFailures  atomic.Uint32
	inFlight       atomic.Int32
	lastUsedNano   atomic.Int64
	idleTTL        time.Duration
}

func (in *instance) touch() {
	in.lastUsedNano.Store(time.Now().UnixNano())
}

type dedicatedSlot struct {
	mu   sync.Mutex
	inst atomic.Pointer[instance]
}

// Options configures the host container pool manager.
type Options struct {
	Assets          assetscontract.Pool
	PoolConfig      config.Pool
	WorkspacesDir   string
	EphemeralDir    string
	ReapInterval    time.Duration
	ReadyTimeout    time.Duration
	ForceDockerDial bool
	Logger          *slog.Logger
}

// Manager coordinates default and per-space shared, dedicated and ephemeral containers on one host.
type Manager struct {
	load      atomic.Pointer[sandbox.Workload]
	instances sync.Map
	history   monitor.Journal
	missedAt  atomic.Int64
	opts      Options
	docker    *docker.DockerClient
	log       *slog.Logger
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	replenish chan struct{}

	stateMu         sync.RWMutex
	dockerAvailable bool
	gvisorAvailable bool
	gvisorRuntime   string
	useDockerDial   bool
	imageReady      bool
	imagePulling    bool
	imageErr        string

	sharedMu    sync.Mutex
	sharedPools map[string]*dedicatedSlot

	dedMu     sync.Mutex
	dedicated map[string]*dedicatedSlot

	warmMu   sync.Mutex
	warmList []*instance

	ephemeralActive atomic.Int32
}

func ResolveSandboxImage(specImage, defaultImage string) string {
	return docker.ResolveSandboxImage(specImage, defaultImage)
}

// Open initializes the host pool manager and starts background image bootstrap,
// warm-pool replenishment and idle container reaping.
func Open(opts Options) (*Manager, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.ReapInterval <= 0 {
		opts.ReapInterval = 15 * time.Second
	}
	if opts.ReadyTimeout <= 0 {
		opts.ReadyTimeout = 15 * time.Second
	}
	if opts.EphemeralDir == "" {
		opts.EphemeralDir = filepath.Join(filepath.Dir(opts.WorkspacesDir), "ephemeral")
	}
	if err := os.MkdirAll(opts.WorkspacesDir, 0711); err != nil {
		return nil, fmt.Errorf("prepare workspaces dir: %w", err)
	}
	if err := os.MkdirAll(opts.EphemeralDir, 0700); err != nil {
		return nil, fmt.Errorf("prepare ephemeral dir: %w", err)
	}
	if err := os.MkdirAll(opts.PoolConfig.SocketRoot, 0700); err != nil {
		return nil, fmt.Errorf("prepare socket root: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		opts:        opts,
		docker:      docker.NewDockerClient(opts.PoolConfig.DockerSocket),
		log:         opts.Logger,
		ctx:         ctx,
		cancel:      cancel,
		replenish:   make(chan struct{}, 1),
		sharedPools: make(map[string]*dedicatedSlot),
		dedicated:   make(map[string]*dedicatedSlot),
	}
	m.wg.Add(3)
	go m.observeLoop()
	go m.bootstrapLoop()
	go m.reapLoop()
	return m, nil
}

// Close stops background loops and tears down all managed containers.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.cancel()
	m.wg.Wait()

	cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	m.sharedMu.Lock()
	sharedSlots := make([]*dedicatedSlot, 0, len(m.sharedPools))
	for _, s := range m.sharedPools {
		sharedSlots = append(sharedSlots, s)
	}
	clear(m.sharedPools)
	m.sharedMu.Unlock()
	for _, s := range sharedSlots {
		s.mu.Lock()
		inst := s.inst.Swap(nil)
		s.mu.Unlock()
		if inst != nil {
			m.destroyInstance(cleanCtx, inst)
		}
	}

	m.warmMu.Lock()
	warm := m.warmList
	m.warmList = nil
	m.warmMu.Unlock()
	for _, inst := range warm {
		m.destroyInstance(cleanCtx, inst)
	}

	m.dedMu.Lock()
	slots := make([]*dedicatedSlot, 0, len(m.dedicated))
	for _, s := range m.dedicated {
		slots = append(slots, s)
	}
	clear(m.dedicated)
	m.dedMu.Unlock()
	for _, s := range slots {
		s.mu.Lock()
		inst := s.inst.Swap(nil)
		s.mu.Unlock()
		if inst != nil {
			m.destroyInstance(cleanCtx, inst)
		}
	}
	return nil
}

// Ready reports whether Docker and the configured sandbox image are ready.
func (m *Manager) Ready() error {
	m.stateMu.RLock()
	defer m.stateMu.RUnlock()
	if !m.dockerAvailable {
		return errors.New("docker daemon unavailable")
	}
	if !m.imageReady {
		if m.imageErr != "" {
			return fmt.Errorf("sandbox image error: %s", m.imageErr)
		}
		return errors.New("sandbox image is still pulling")
	}
	return nil
}

// Stats returns a live snapshot of container pool health and active counts.
func (m *Manager) Stats() sandbox.PoolStats {
	m.stateMu.RLock()
	stats := sandbox.PoolStats{
		DockerAvailable: m.dockerAvailable,
		GVisorAvailable: m.gvisorAvailable,
		Image:           m.opts.PoolConfig.Image,
		ImageReady:      m.imageReady,
		ImagePulling:    m.imagePulling,
		ImageError:      m.imageErr,
		WarmTarget:      m.opts.PoolConfig.WarmPoolSize,
		EphemeralActive: int(m.ephemeralActive.Load()),
	}
	m.stateMu.RUnlock()

	m.sharedMu.Lock()
	for _, s := range m.sharedPools {
		if s.inst.Load() != nil {
			stats.SharedReady++
		}
	}
	m.sharedMu.Unlock()

	m.dedMu.Lock()
	for _, s := range m.dedicated {
		if s.inst.Load() != nil {
			stats.DedicatedActive++
		}
	}
	m.dedMu.Unlock()

	m.warmMu.Lock()
	stats.WarmStandby = len(m.warmList)
	m.warmMu.Unlock()
	return stats
}

// ServeHTTP wakes or selects the appropriate container tier (honoring space-level
// directory and container isolation) and streams the request without buffering.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request, req DispatchRequest) {
	var inst *instance
	var release func()
	var err error

	if m.opts.Assets != nil {
		view, e := m.opts.Assets.View(req.Group)
		if e != nil {
			writePoolError(w, e)
			return
		}
		req.Space.HasMounts = len(view.Targets) > 0
		req.Space.Group = req.Group
		if req.Group != "" && req.Group != "default" {
			req.Space.PoolKey = "space:" + req.Group
		}
	}
	tier := req.Isolation
	if !sandbox.ValidIsolation(tier) {
		tier = sandbox.IsolationShared
	}

	switch tier {
	case sandbox.IsolationDedicated:
		inst, release, err = m.ensureDedicated(r.Context(), req)
	case sandbox.IsolationEphemeral:
		inst, release, err = m.acquireEphemeral(r.Context(), req)
	default:
		inst, release, err = m.ensureSharedPool(r.Context(), req.Space)
	}
	if err != nil {
		writePoolError(w, err)
		return
	}
	defer release()
	if req.OnActivity != nil && !req.Stateless {
		defer req.OnActivity(req.Key)
	}

	proxy := newContainerProxy(inst.transport, execIdentity{
		Subject:     req.Key,
		Group:       req.Group,
		Namespace:   req.Namespace,
		UID:         req.UID,
		Permissions: req.Permissions,
	}, func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
		if errors.Is(proxyErr, context.Canceled) {
			return
		}
		if tier == sandbox.IsolationShared {
			slot := lockSlot(&m.sharedMu, m.sharedPools, inst.poolKey, false)
			if slot != nil {
				if slot.inst.CompareAndSwap(inst, nil) {
					go m.destroyInstance(context.Background(), inst)
				}
				unlockSlot(&m.sharedMu, m.sharedPools, inst.poolKey, slot)
			}
		}
		writePoolError(rw, sandbox.NewError(http.StatusBadGateway, "executor_unreachable", "sandbox container connection failed"))
	})
	proxy.ServeHTTP(w, r)
}

func writePoolError(w http.ResponseWriter, err error) {
	var api *sandbox.Error
	if !errors.As(err, &api) {
		api = sandbox.Internal("container pool error")
	}
	status := api.Status
	if status == 0 {
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api)
}

// PublishPolicy forwards updated per-scope resource limits to running containers.
func (m *Manager) PublishPolicy(ctx context.Context, scope admission.Scope, values sandbox.PolicyValues) {
	payload := map[string]any{
		"namespace":     scope.Namespace,
		"identity_hash": scope.Key,
		"values":        values,
	}
	m.forEachLiveContainer(func(inst *instance) {
		_ = queryContainerJSON(ctx, inst.controlClient, http.MethodPost, "/internal/v1/policy", payload, nil)
	})
}

// Tasks aggregates background jobs running inside shared and dedicated containers.
func (m *Manager) Tasks(ctx context.Context, allows func(namespace string) bool) []sandbox.TaskInfo {
	return m.TasksScoped(ctx, func(_, ns string) bool {
		return allows == nil || allows(ns)
	})
}

// TasksScoped aggregates background jobs filtered by group and namespace.
func (m *Manager) TasksScoped(ctx context.Context, allows func(group, namespace string) bool) []sandbox.TaskInfo {
	var all []sandbox.TaskInfo
	var mu sync.Mutex
	m.forEachLiveContainer(func(inst *instance) {
		var out struct {
			Tasks []sandbox.TaskInfo `json:"tasks"`
		}
		if queryContainerJSON(ctx, inst.controlClient, http.MethodGet, "/internal/v1/tasks", nil, &out) == nil {
			mu.Lock()
			for _, t := range out.Tasks {
				grp := t.Group
				if grp == "" {
					grp = "default"
				}
				if allows == nil || allows(grp, t.Namespace) {
					all = append(all, t)
				}
			}
			mu.Unlock()
		}
	})
	return all
}

// StopTask stops a background job inside whichever live container owns jobID.
func (m *Manager) StopTask(ctx context.Context, jobID string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error) {
	var target *instance
	m.forEachLiveContainer(func(inst *instance) {
		if target != nil {
			return
		}
		var out struct {
			Tasks []sandbox.TaskInfo `json:"tasks"`
		}
		if queryContainerJSON(ctx, inst.controlClient, http.MethodGet, "/internal/v1/tasks", nil, &out) != nil {
			return
		}
		for _, t := range out.Tasks {
			if t.ID == jobID && (allows == nil || allows(t.Namespace, t.IdentityHash)) {
				target = inst
				return
			}
		}
	})
	if target == nil {
		return sandbox.TaskInfo{}, sandbox.NotFound("task not found")
	}
	var stopped sandbox.TaskInfo
	if err := queryContainerJSON(ctx, target.controlClient, http.MethodPost, "/internal/v1/tasks/"+jobID+"/stop", nil, &stopped); err != nil {
		return sandbox.TaskInfo{}, err
	}
	return stopped, nil
}

func (m *Manager) forEachLiveContainer(fn func(*instance)) {
	var list []*instance
	m.sharedMu.Lock()
	for _, s := range m.sharedPools {
		if inst := s.inst.Load(); inst != nil {
			list = append(list, inst)
		}
	}
	m.sharedMu.Unlock()

	m.dedMu.Lock()
	for _, s := range m.dedicated {
		if inst := s.inst.Load(); inst != nil {
			list = append(list, inst)
		}
	}
	m.dedMu.Unlock()

	for _, inst := range list {
		fn(inst)
	}
}
