package pool

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/execauth"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// DispatchRequest carries a verified caller identity and policy envelope for one
// execution-channel HTTP/WS/MCP request.
type DispatchRequest struct {
	Key         string
	Namespace   string
	Workspace   string
	UID         int
	Isolation   string
	Stateless   bool
	NetworkNone bool
	Runtime     string
	IdleTTL     time.Duration
	Permissions []string
	OnActivity  func(key string)
}

type instance struct {
	id            string
	dockerID      string
	tier          string
	tenantMode    string
	subject       string
	oneShot       bool
	socketDir     string
	socketPath    string
	tempWorkspace string
	transport     *http.Transport
	controlClient *http.Client
	inFlight      atomic.Int32
	lastUsedNano  atomic.Int64
	idleTTL       time.Duration
}

func (in *instance) touch() {
	in.lastUsedNano.Store(time.Now().UnixNano())
}

type dedicatedSlot struct {
	mu   sync.Mutex
	inst atomic.Pointer[instance]
}

// Options allows tests to override reaper timing and startup behavior.
type Options struct {
	PoolConfig    config.Pool
	WorkspacesDir string
	EphemeralDir  string
	ReapInterval  time.Duration
	ReadyTimeout  time.Duration
	Logger        *slog.Logger
}

// Manager coordinates shared, dedicated and ephemeral containers on one host.
type Manager struct {
	opts      Options
	docker    *DockerClient
	signer    *execauth.Signer
	log       *slog.Logger
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	replenish chan struct{}

	stateMu         sync.RWMutex
	dockerAvailable bool
	gvisorAvailable bool
	gvisorRuntime   string
	imageReady      bool
	imagePulling    bool
	imageErr        string

	sharedMu sync.Mutex
	shared   *instance

	dedMu     sync.Mutex
	dedicated map[string]*dedicatedSlot

	warmMu   sync.Mutex
	warmList []*instance

	ephemeralActive atomic.Int32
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
	signer, err := execauth.Generate()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		opts:      opts,
		docker:    NewDockerClient(opts.PoolConfig.DockerSocket),
		signer:    signer,
		log:       opts.Logger,
		ctx:       ctx,
		cancel:    cancel,
		replenish: make(chan struct{}, 1),
		dedicated: make(map[string]*dedicatedSlot),
	}
	m.wg.Add(2)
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
	shared := m.shared
	m.shared = nil
	m.sharedMu.Unlock()
	if shared != nil {
		m.destroyInstance(cleanCtx, shared)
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
	m.dedicated = make(map[string]*dedicatedSlot)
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
	if m.shared != nil {
		stats.SharedReady = 1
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

// PullImage triggers an immediate image pull and refreshes the warm shared pool.
func (m *Manager) PullImage(ctx context.Context, image string) error {
	if strings.TrimSpace(image) == "" {
		image = m.opts.PoolConfig.Image
	}
	m.stateMu.Lock()
	m.opts.PoolConfig.Image = image
	m.imagePulling = true
	m.imageErr = ""
	m.stateMu.Unlock()

	used, err := m.docker.PullImageWithOptions(ctx, image, PullOptions{
		Mirrors:      m.opts.PoolConfig.ImageMirrors,
		StallTimeout: 45 * time.Second,
	})
	m.stateMu.Lock()
	m.imagePulling = false
	if err != nil {
		m.imageErr = err.Error()
		m.stateMu.Unlock()
		return err
	}
	m.imageReady = true
	m.dockerAvailable = true
	m.stateMu.Unlock()
	if used != "" && used != image {
		m.log.Info("pulled sandbox image via registry mirror", "image", image, "source", used)
	}

	_, _ = m.ensureShared(ctx)
	m.triggerReplenish()
	return nil
}

func (m *Manager) bootstrapLoop() {
	defer m.wg.Done()
	for m.ctx.Err() == nil {
		if err := m.bootstrapOnce(); err == nil {
			m.warmLoop()
			return
		}
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (m *Manager) bootstrapOnce() error {
	if err := m.docker.Ping(m.ctx); err != nil {
		m.stateMu.Lock()
		m.dockerAvailable = false
		m.imageErr = "cannot connect to Docker Engine: " + err.Error()
		m.stateMu.Unlock()
		return err
	}
	runtimes, _ := m.docker.DetectRuntimes(m.ctx)
	gvisorRT := ""
	if runtimes["runbox-runsc"] {
		gvisorRT = "runbox-runsc"
	} else if runtimes["runsc"] {
		gvisorRT = "runsc"
	}

	m.stateMu.Lock()
	m.dockerAvailable = true
	m.gvisorAvailable = gvisorRT != ""
	m.gvisorRuntime = gvisorRT
	image := m.opts.PoolConfig.Image
	m.stateMu.Unlock()

	// Reap orphaned containers from any previous unclean host crash for this root.
	if orphans, err := m.docker.ListManagedContainers(m.ctx, m.opts.WorkspacesDir); err == nil {
		for _, c := range orphans {
			_ = m.docker.RemoveContainer(m.ctx, c.DockerID)
		}
	}

	exists, err := m.docker.ImageExists(m.ctx, image)
	if err != nil {
		return err
	}
	if !exists {
		if !m.opts.PoolConfig.AutoPull {
			m.stateMu.Lock()
			m.imageErr = fmt.Sprintf("image %s not present locally and auto-pull is disabled", image)
			m.stateMu.Unlock()
			return errors.New("image missing")
		}
		m.log.Info("auto-pulling sandbox image", "image", image)
		if err := m.PullImage(m.ctx, image); err != nil {
			m.log.Warn("sandbox image pull failed", "image", image, "error", err)
			return err
		}
		return nil
	}

	m.stateMu.Lock()
	m.imageReady = true
	m.imageErr = ""
	m.stateMu.Unlock()

	if _, err := m.ensureShared(m.ctx); err != nil {
		m.log.Warn("initial shared container warm-up failed", "error", err)
	}
	m.triggerReplenish()
	return nil
}

func (m *Manager) triggerReplenish() {
	select {
	case m.replenish <- struct{}{}:
	default:
	}
}

func (m *Manager) warmLoop() {
	for {
		m.fillWarmPool()
		select {
		case <-m.ctx.Done():
			return
		case <-m.replenish:
		case <-time.After(10 * time.Second):
		}
	}
}

func (m *Manager) fillWarmPool() {
	target := m.opts.PoolConfig.WarmPoolSize
	if target <= 0 {
		return
	}
	for m.ctx.Err() == nil {
		m.warmMu.Lock()
		cur := len(m.warmList)
		m.warmMu.Unlock()
		if cur >= target {
			return
		}
		inst, err := m.spawnEphemeral(m.ctx, "", "", true, m.selectRuntime(sandbox.IsolationEphemeral, ""))
		if err != nil {
			m.log.Warn("warm standby container spawn failed", "error", err)
			return
		}
		m.warmMu.Lock()
		if m.ctx.Err() != nil || len(m.warmList) >= target {
			m.warmMu.Unlock()
			m.destroyInstance(context.Background(), inst)
			return
		}
		m.warmList = append(m.warmList, inst)
		m.warmMu.Unlock()
	}
}

func (m *Manager) popWarm() *instance {
	m.warmMu.Lock()
	defer m.warmMu.Unlock()
	n := len(m.warmList)
	if n == 0 {
		return nil
	}
	inst := m.warmList[n-1]
	m.warmList[n-1] = nil
	m.warmList = m.warmList[:n-1]
	m.triggerReplenish()
	return inst
}

func (m *Manager) selectRuntime(tier, requested string) string {
	m.stateMu.RLock()
	gvisorOK := m.gvisorAvailable
	gvisorRT := m.gvisorRuntime
	m.stateMu.RUnlock()

	want := requested
	if want == "" {
		if tier == sandbox.IsolationEphemeral {
			want = m.opts.PoolConfig.EphemeralRuntime
		} else {
			want = m.opts.PoolConfig.DefaultRuntime
		}
	}
	if want == sandbox.RuntimeRunsc {
		if gvisorOK {
			return gvisorRT
		}
		return sandbox.RuntimeRunc
	}
	return sandbox.RuntimeRunc
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func (m *Manager) spawnInstance(ctx context.Context, tier, tenantMode, subject, workspaceDir, runtime string, oneShot, netNone bool, tempWorkspace string, idleTTL time.Duration) (*instance, error) {
	if err := m.Ready(); err != nil {
		return nil, sandbox.NewError(http.StatusServiceUnavailable, "pool_not_ready", err.Error())
	}
	cid := newID("ctr_")
	sockDir := filepath.Join(m.opts.PoolConfig.SocketRoot, cid)
	if err := os.MkdirAll(sockDir, 0700); err != nil {
		return nil, err
	}
	sockPath := filepath.Join(sockDir, "exec.sock")

	m.stateMu.RLock()
	image := m.opts.PoolConfig.Image
	m.stateMu.RUnlock()

	dockerID, err := m.docker.CreateAndStart(ctx, ContainerSpec{
		Name:          "runbox-" + tier + "-" + strings.TrimPrefix(cid, "ctr_"),
		ContainerID:   cid,
		Scope:         m.opts.WorkspacesDir,
		Image:         image,
		Tier:          tier,
		TenantMode:    tenantMode,
		Subject:       subject,
		OneShot:       oneShot,
		PublicKeyHex:  m.signer.PublicKeyHex(),
		WorkspaceBind: workspaceDir,
		SocketDirBind: sockDir,
		Runtime:       runtime,
		NetworkNone:   netNone,
		CPUs:          m.opts.PoolConfig.ContainerCPUs,
		MemoryMB:      m.opts.PoolConfig.ContainerMemMB,
		PIDs:          m.opts.PoolConfig.ContainerPIDs,
	})
	if err != nil {
		_ = os.RemoveAll(sockDir)
		return nil, err
	}

	transport := newSocketTransport(sockPath)
	ctrlClient := &http.Client{Transport: transport, Timeout: 8 * time.Second}
	inst := &instance{
		id:            cid,
		dockerID:      dockerID,
		tier:          tier,
		tenantMode:    tenantMode,
		subject:       subject,
		oneShot:       oneShot,
		socketDir:     sockDir,
		socketPath:    sockPath,
		tempWorkspace: tempWorkspace,
		transport:     transport,
		controlClient: ctrlClient,
		idleTTL:       idleTTL,
	}
	inst.touch()

	if err := m.waitReady(ctx, inst); err != nil {
		m.destroyInstance(context.Background(), inst)
		return nil, err
	}
	return inst, nil
}

func (m *Manager) waitReady(ctx context.Context, inst *instance) error {
	waitCtx, cancel := context.WithTimeout(ctx, m.opts.ReadyTimeout)
	defer cancel()
	delay := 15 * time.Millisecond
	for {
		req, _ := http.NewRequestWithContext(waitCtx, http.MethodGet, "http://unix/ready", nil)
		resp, err := inst.controlClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-waitCtx.Done():
			return sandbox.NewError(http.StatusServiceUnavailable, "container_timeout", "sandbox container did not become ready in time")
		case <-time.After(delay):
			delay = min(150*time.Millisecond, delay*2)
		}
	}
}

func (m *Manager) destroyInstance(ctx context.Context, inst *instance) {
	if inst == nil {
		return
	}
	inst.transport.CloseIdleConnections()
	_ = m.docker.RemoveContainer(ctx, inst.dockerID)
	_ = os.RemoveAll(inst.socketDir)
	if inst.tempWorkspace != "" {
		_ = os.RemoveAll(inst.tempWorkspace)
	}
}

func (m *Manager) ensureShared(ctx context.Context) (*instance, error) {
	m.sharedMu.Lock()
	defer m.sharedMu.Unlock()
	if m.shared != nil {
		return m.shared, nil
	}
	rt := m.selectRuntime(sandbox.IsolationShared, "")
	inst, err := m.spawnInstance(ctx, sandbox.IsolationShared, "multi", "", m.opts.WorkspacesDir, rt, false, false, "", 0)
	if err != nil {
		return nil, err
	}
	m.shared = inst
	return inst, nil
}

func (m *Manager) getDedicatedSlot(key string) *dedicatedSlot {
	m.dedMu.Lock()
	defer m.dedMu.Unlock()
	s := m.dedicated[key]
	if s == nil {
		s = &dedicatedSlot{}
		m.dedicated[key] = s
	}
	return s
}

func (m *Manager) ensureDedicated(ctx context.Context, req DispatchRequest) (*instance, func(), error) {
	// Detach any cached helper in the shared container before mounting into a dedicated container.
	_ = m.evictFromShared(ctx, req.Key, req.UID, false)

	slot := m.getDedicatedSlot(req.Key)
	slot.mu.Lock()
	inst := slot.inst.Load()
	if inst == nil {
		ttl := req.IdleTTL
		if ttl <= 0 {
			ttl = m.opts.PoolConfig.IdleTTL
		}
		rt := m.selectRuntime(sandbox.IsolationDedicated, req.Runtime)
		var err error
		inst, err = m.spawnInstance(ctx, sandbox.IsolationDedicated, "single", req.Key, req.Workspace, rt, false, req.NetworkNone, "", ttl)
		if err != nil {
			slot.mu.Unlock()
			return nil, nil, err
		}
		slot.inst.Store(inst)
	}
	inst.inFlight.Add(1)
	inst.touch()
	slot.mu.Unlock()

	release := func() {
		inst.touch()
		inst.inFlight.Add(-1)
	}
	return inst, release, nil
}

func (m *Manager) spawnEphemeral(ctx context.Context, subject, workspaceDir string, netNone bool, runtime string) (*instance, error) {
	tempDir := ""
	if workspaceDir == "" {
		tempDir = filepath.Join(m.opts.EphemeralDir, newID("tmp_"))
		if err := os.MkdirAll(tempDir, 0700); err != nil {
			return nil, err
		}
		workspaceDir = tempDir
	}
	return m.spawnInstance(ctx, sandbox.IsolationEphemeral, "single", subject, workspaceDir, runtime, true, netNone, tempDir, 0)
}

func (m *Manager) acquireEphemeral(ctx context.Context, req DispatchRequest) (*instance, func(), error) {
	rt := m.selectRuntime(sandbox.IsolationEphemeral, req.Runtime)
	var inst *instance
	var err error
	if req.Stateless {
		inst = m.popWarm()
		if inst == nil {
			inst, err = m.spawnEphemeral(ctx, "", "", true, rt)
			if err != nil {
				return nil, nil, err
			}
		}
	} else {
		if err := m.evictFromShared(ctx, req.Key, req.UID, false); err != nil {
			return nil, nil, err
		}
		m.stopDedicated(ctx, req.Key)
		inst, err = m.spawnEphemeral(ctx, req.Key, req.Workspace, true, rt)
		if err != nil {
			return nil, nil, err
		}
	}
	m.ephemeralActive.Add(1)
	release := func() {
		m.ephemeralActive.Add(-1)
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.destroyInstance(cleanCtx, inst)
	}
	return inst, release, nil
}

// ServeHTTP wakes or selects the appropriate container tier and streams the
// request over the container's bind-mounted Unix domain socket without buffering.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request, req DispatchRequest) {
	var inst *instance
	var release func()
	var err error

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
		inst, err = m.ensureShared(r.Context())
		if err == nil {
			inst.inFlight.Add(1)
			inst.touch()
			release = func() {
				inst.touch()
				inst.inFlight.Add(-1)
			}
		}
	}
	if err != nil {
		writePoolError(w, err)
		return
	}
	defer release()
	if req.OnActivity != nil && !req.Stateless {
		defer req.OnActivity(req.Key)
	}

	tok, err := m.signer.Mint(execauth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: req.Key},
		ContainerID:      inst.id,
		TenantMode:       inst.tenantMode,
		Namespace:        req.Namespace,
		UID:              req.UID,
		OneShot:          inst.oneShot,
		Permissions:      req.Permissions,
	}, 10*time.Minute)
	if err != nil {
		writePoolError(w, err)
		return
	}

	proxy := newContainerProxy(inst.transport, tok, func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
		if errors.Is(proxyErr, context.Canceled) {
			return
		}
		// If the warm shared container died unexpectedly, drop it so the next call respawns cleanly.
		if tier == sandbox.IsolationShared {
			m.sharedMu.Lock()
			if m.shared == inst {
				m.shared = nil
				go m.destroyInstance(context.Background(), inst)
			}
			m.sharedMu.Unlock()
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

func (m *Manager) evictFromShared(ctx context.Context, key string, uid int, force bool) error {
	m.sharedMu.Lock()
	shared := m.shared
	m.sharedMu.Unlock()
	if shared == nil {
		return nil
	}
	ctrlTok, err := m.signer.MintControl(shared.id, time.Minute)
	if err != nil {
		return err
	}
	return queryContainerJSON(ctx, shared.controlClient, http.MethodPost, "/internal/v1/evict", ctrlTok, map[string]any{
		"identity_hash": key,
		"uid":           uid,
		"force":         force,
	}, nil)
}

func (m *Manager) stopDedicated(ctx context.Context, key string) {
	m.dedMu.Lock()
	slot := m.dedicated[key]
	m.dedMu.Unlock()
	if slot == nil {
		return
	}
	slot.mu.Lock()
	inst := slot.inst.Swap(nil)
	slot.mu.Unlock()
	if inst != nil {
		m.destroyInstance(ctx, inst)
	}
}

// EvictIdentity stops any dedicated container for key and detaches helpers in
// the shared container prior to workspace deletion or live migration.
func (m *Manager) EvictIdentity(ctx context.Context, key string, uid int, force bool) error {
	m.stopDedicated(ctx, key)
	return m.evictFromShared(ctx, key, uid, force)
}

// PublishPolicy forwards updated per-scope resource limits to running containers.
func (m *Manager) PublishPolicy(ctx context.Context, scope resource.Scope, values sandbox.PolicyValues) {
	payload := map[string]any{
		"namespace":     scope.Namespace,
		"identity_hash": scope.Key,
		"values":        values,
	}
	m.forEachLiveContainer(func(inst *instance) {
		if ctrlTok, err := m.signer.MintControl(inst.id, 30*time.Second); err == nil {
			_ = queryContainerJSON(ctx, inst.controlClient, http.MethodPost, "/internal/v1/policy", ctrlTok, payload, nil)
		}
	})
}

// Tasks aggregates background jobs running inside shared and dedicated containers.
func (m *Manager) Tasks(ctx context.Context, allows func(namespace string) bool) []sandbox.TaskInfo {
	var all []sandbox.TaskInfo
	var mu sync.Mutex
	m.forEachLiveContainer(func(inst *instance) {
		ctrlTok, err := m.signer.MintControl(inst.id, 30*time.Second)
		if err != nil {
			return
		}
		var out struct {
			Tasks []sandbox.TaskInfo `json:"tasks"`
		}
		if queryContainerJSON(ctx, inst.controlClient, http.MethodGet, "/internal/v1/tasks", ctrlTok, nil, &out) == nil {
			mu.Lock()
			for _, t := range out.Tasks {
				if allows == nil || allows(t.Namespace) {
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
		ctrlTok, err := m.signer.MintControl(inst.id, 30*time.Second)
		if err != nil {
			return
		}
		var out struct {
			Tasks []sandbox.TaskInfo `json:"tasks"`
		}
		if queryContainerJSON(ctx, inst.controlClient, http.MethodGet, "/internal/v1/tasks", ctrlTok, nil, &out) != nil {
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
	ctrlTok, err := m.signer.MintControl(target.id, 30*time.Second)
	if err != nil {
		return sandbox.TaskInfo{}, err
	}
	var stopped sandbox.TaskInfo
	if err := queryContainerJSON(ctx, target.controlClient, http.MethodPost, "/internal/v1/tasks/"+jobID+"/stop", ctrlTok, nil, &stopped); err != nil {
		return sandbox.TaskInfo{}, err
	}
	return stopped, nil
}

func (m *Manager) forEachLiveContainer(fn func(*instance)) {
	var list []*instance
	m.sharedMu.Lock()
	if m.shared != nil {
		list = append(list, m.shared)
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

func (m *Manager) reapLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.opts.ReapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.reapIdleDedicated()
		}
	}
}

func (m *Manager) reapIdleDedicated() {
	m.dedMu.Lock()
	keys := make([]string, 0, len(m.dedicated))
	slots := make([]*dedicatedSlot, 0, len(m.dedicated))
	for k, s := range m.dedicated {
		keys = append(keys, k)
		slots = append(slots, s)
	}
	m.dedMu.Unlock()

	now := time.Now()
	for i, slot := range slots {
		slot.mu.Lock()
		inst := slot.inst.Load()
		if inst == nil || inst.inFlight.Load() > 0 {
			slot.mu.Unlock()
			continue
		}
		idleTTL := inst.idleTTL
		if idleTTL <= 0 {
			idleTTL = m.opts.PoolConfig.IdleTTL
		}
		lastHost := time.Unix(0, inst.lastUsedNano.Load())
		if now.Sub(lastHost) < idleTTL {
			slot.mu.Unlock()
			continue
		}
		ctrlTok, err := m.signer.MintControl(inst.id, 15*time.Second)
		if err != nil {
			slot.mu.Unlock()
			continue
		}
		var state sandbox.ExecutorState
		probeCtx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
		err = queryContainerJSON(probeCtx, inst.controlClient, http.MethodGet, "/internal/v1/state", ctrlTok, nil, &state)
		cancel()
		if err == nil {
			if state.ActiveOps > 0 || state.RunningJobs > 0 || state.ActiveSessions > 0 {
				inst.touch()
				slot.mu.Unlock()
				continue
			}
			if state.LastActivityUnixMilli > 0 {
				lastContainer := time.UnixMilli(state.LastActivityUnixMilli)
				if now.Sub(lastContainer) < idleTTL {
					slot.mu.Unlock()
					continue
				}
			}
		}
		// Evict idle dedicated container while preserving the host workspace directory.
		slot.inst.Store(nil)
		slot.mu.Unlock()
		m.log.Info("reaping idle dedicated container", "key", keys[i], "container_id", inst.id)
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		m.destroyInstance(cleanCtx, inst)
		cleanCancel()
	}
}
