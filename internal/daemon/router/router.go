// Package router assembles the single-port (:8099) HTTP, MCP, cluster, and Admin routes for runboxd.
package router

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xy200303/runbox/admin"
	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/middleware"
	assetscontroller "github.com/xy200303/runbox/internal/daemon/module/assets/controller"
	assetsservice "github.com/xy200303/runbox/internal/daemon/module/assets/service"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	authcontroller "github.com/xy200303/runbox/internal/daemon/module/auth/controller"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	clustercontract "github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	clustercontroller "github.com/xy200303/runbox/internal/daemon/module/cluster/controller"
	clusterservice "github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	policycontroller "github.com/xy200303/runbox/internal/daemon/module/policy/controller"
	policyservice "github.com/xy200303/runbox/internal/daemon/module/policy/service"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	poolcontroller "github.com/xy200303/runbox/internal/daemon/module/pool/controller"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	transfercontroller "github.com/xy200303/runbox/internal/daemon/module/transfer/controller"
	transferservice "github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	execcontroller "github.com/xy200303/runbox/internal/executor/controller"
	execservice "github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Dependencies groups all domain services bound to the HTTP router.
type Dependencies struct {
	Assets     *assetsservice.Service
	Config     config.Config
	Cache      cache.Cache
	Tokens     *authservice.Service
	Identities *authservice.Registry
	Policy     *policyservice.Service
	Host       *transferservice.Service
	Pool       poolcontract.Manager
	Controller *clusterservice.Controller
	LocalNode  *clusterservice.LocalNode
	Worker     *clusterservice.Worker
	PingState  func(context.Context) error
	Logger     *slog.Logger
}

// Server exposes the assembled HTTP handler and optional separate AdminHandler.
type Server struct {
	assets      *assetsservice.Service
	mu          sync.RWMutex
	cfg         config.Config
	cache       cache.Cache
	tokens      *authservice.Service
	identities  *authservice.Registry
	policy      *policyservice.Service
	host        *transferservice.Service
	pool        poolcontract.Manager
	controller  *clusterservice.Controller
	localNode   *clusterservice.LocalNode
	worker      *clusterservice.Worker
	pingState   func(context.Context) error
	log         *slog.Logger
	started     time.Time
	features    map[string]bool
	metrics     *metrics
	mainHandler atomic.Pointer[http.Handler]

	readyMu  sync.Mutex
	readyAt  time.Time
	readyErr error
}

// Compile-time check that executor/service satisfies the public Backend contract.
var _ sandbox.Backend = (*execservice.Service)(nil)

func New(deps Dependencies) *Server {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	cfg := deps.Config
	cfg.Token, cfg.ReadOnlyToken = "", ""
	cfg.JoinToken, cfg.DBDSN, cfg.RedisURL = "", "", ""
	if cfg.AllowAnonymous || cfg.Role == config.Worker {
		cfg.AdminEnabled = false
	}
	if cfg.IsClusterServer() {
		if cfg.ControllerURL == "" {
			cfg.ControllerURL = cfg.AdvertiseURL
		}
		if cfg.AdvertiseURL == "" {
			cfg.AdvertiseURL = cfg.ControllerURL
		}
	}
	if deps.Host != nil && deps.Tokens != nil {
		deps.Host.SetSpaceLookup(deps.Tokens.LookupSpace)
	}

	feats := execcontroller.DetectFeatures()
	feats["group_mounts"] = deps.Assets != nil
	feats["transfers"] = !cfg.AllowAnonymous
	feats["presigned_urls"] = !cfg.AllowAnonymous
	feats["identity_cgroup_v2"] = false
	feats["identity_network"] = false
	if deps.Controller != nil {
		feats["routes"] = true
	}
	if deps.Pool != nil {
		feats["container_pool"] = true
		if deps.Worker != nil {
			deps.Worker.SetPool(deps.Pool)
		}
	}

	s := &Server{
		assets:     deps.Assets,
		cfg:        cfg,
		cache:      deps.Cache,
		tokens:     deps.Tokens,
		identities: deps.Identities,
		policy:     deps.Policy,
		host:       deps.Host,
		pool:       deps.Pool,
		controller: deps.Controller,
		localNode:  deps.LocalNode,
		worker:     deps.Worker,
		pingState:  deps.PingState,
		log:        logger,
		started:    time.Now(),
		features:   feats,
		metrics:    &metrics{},
	}
	s.rebuild()
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := s.mainHandler.Load()
		(*h).ServeHTTP(w, r)
	})
}

func (s *Server) Features() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.features)
}

func (s *Server) BindPool(p poolcontract.Manager) {
	s.mu.Lock()
	s.pool = p
	if p != nil {
		s.features["container_pool"] = true
		if s.worker != nil {
			s.worker.SetPool(p)
		}
	} else {
		delete(s.features, "container_pool")
	}
	s.rebuildLocked()
	s.mu.Unlock()
}

func (s *Server) BindController(ctrl *clusterservice.Controller) {
	s.mu.Lock()
	s.controller = ctrl
	if ctrl != nil {
		s.features["routes"] = true
	} else {
		delete(s.features, "routes")
	}
	s.rebuildLocked()
	s.mu.Unlock()
}

func (s *Server) BindLocalNode(ln *clusterservice.LocalNode) {
	s.mu.Lock()
	s.localNode = ln
	s.rebuildLocked()
	s.mu.Unlock()
}

func (s *Server) BindWorker(w *clusterservice.Worker) {
	s.mu.Lock()
	s.worker = w
	if w != nil && s.pool != nil {
		w.SetPool(s.pool)
	}
	s.rebuildLocked()
	s.mu.Unlock()
}

func (s *Server) SetAdvertiseURL(url string) {
	s.mu.Lock()
	s.cfg.AdvertiseURL = url
	s.rebuildLocked()
	s.mu.Unlock()
}

func (s *Server) rebuild() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rebuildLocked()
}

type controllerSet struct {
	access       *middleware.Access
	authCtrl     *authcontroller.Handler
	policyCtrl   *policycontroller.Handler
	poolCtrl     *poolcontroller.Handler
	transferCtrl *transfercontroller.Handler
	clusterCtrl  *clustercontroller.Handler
	execCtrl     *execcontroller.Handler
	hasCluster   bool
}

func (s *Server) buildControllersLocked() controllerSet {
	var tokenAuth authcontract.Authenticator
	if s.tokens != nil {
		tokenAuth = s.tokens
	}
	var idDir authcontract.IdentityDirectory
	if s.identities != nil {
		idDir = s.identities
	}
	var ctrlPlane clustercontract.ControlPlane
	if s.controller != nil {
		ctrlPlane = s.controller
	}
	var hostContract transfercontract.WorkspaceHost
	var execSvc *execservice.Service
	if s.host != nil {
		hostContract = s.host
		execSvc = s.host.Executor()
	}

	access := &middleware.Access{
		Config: s.cfg,
		Tokens: tokenAuth,
		Logger: s.log,
	}
	if s.localNode != nil {
		access.LocalNode = s.localNode
	}
	if s.worker != nil {
		access.Worker = s.worker
	}

	var sessions *authservice.SessionManager
	if s.cfg.AdminUIEnabled && tokenAuth != nil && s.cache != nil {
		sessions = authservice.NewSessionManager(tokenAuth, s.cache, s.cfg.TLSCert)
	}
	authCtrl := authcontroller.New(s.cfg, s.tokens, sessions, access, s.pool, ctrlPlane, s.log)
	if sessions != nil {
		access.Session = authCtrl.VerifySession
	}

	feats := maps.Clone(s.features)
	execCtrl := execcontroller.New(
		s.cfg,
		execSvc,
		func(c *gin.Context) (sandbox.Identity, caller.Permissions, error) {
			id, err := access.Identity(c)
			if err != nil {
				return sandbox.Identity{}, caller.Permissions{}, err
			}
			tok := middleware.Caller(c)
			return id, tok.ToPermissions(), nil
		},
		execcontroller.Options{
			Features: feats,
			Hooks: execcontroller.MetricsHooks{
				OnExecStart: func() {
					s.metrics.execTotal.Add(1)
					s.metrics.activeExecs.Add(1)
				},
				OnExecEnd: func() {
					s.metrics.activeExecs.Add(-1)
				},
				OnExecError: s.metrics.observeExecError,
				OnUploadBytes: func(n int64) {
					s.metrics.uploadBytes.Add(n)
				},
			},
		},
		s.log,
	)

	poolCtrl := poolcontroller.New(s.pool, access, tokenAuth, hostContract, s.log)
	transferCtrl := transfercontroller.New(
		s.cfg,
		s.host,
		execCtrl,
		access,
		tokenAuth,
		s.pool,
		transfercontroller.Metrics{
			UploadBytes:      &s.metrics.uploadBytes,
			DownloadBytes:    &s.metrics.downloadBytes,
			WorkspaceDeletes: &s.metrics.workspaceDeletes,
		},
		s.log,
	)
	policyCtrl := policycontroller.New(
		s.cfg,
		s.policy,
		access,
		tokenAuth,
		idDir,
		hostContract,
		s.pool,
		ctrlPlane,
		policycontroller.ByteCounters{
			UploadBytes:   &s.metrics.uploadBytes,
			DownloadBytes: &s.metrics.downloadBytes,
		},
		s.log, s.readiness, s.started,
	)
	clusterCtrl := clustercontroller.New(
		s.cfg,
		s.controller,
		access,
		hostContract,
		&s.metrics.routesResolved,
		policyCtrl.MonitorEvents,
		policyCtrl.StreamSSE,
		s.log,
	)
	return controllerSet{
		access:       access,
		authCtrl:     authCtrl,
		policyCtrl:   policyCtrl,
		poolCtrl:     poolCtrl,
		transferCtrl: transferCtrl,
		clusterCtrl:  clusterCtrl,
		execCtrl:     execCtrl,
		hasCluster:   s.controller != nil,
	}
}

func (s *Server) rebuildLocked() {
	cs := s.buildControllersLocked()
	var h http.Handler = s.buildMainEngine(cs)
	s.mainHandler.Store(&h)
}

func (s *Server) newBaseEngine() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = true
	_ = engine.SetTrustedProxies(nil)
	engine.Use(
		httpx.Recovery(s.log),
		httpx.SecurityHeaders(),
		httpx.AccessLog(s.log, s.metrics.observeStatus),
	)
	return engine
}

func (s *Server) buildMainEngine(cs controllerSet) *gin.Engine {
	engine := s.newBaseEngine()

	engine.GET("/health", s.handleHealth)
	engine.GET("/ready", s.handleReady)
	engine.GET("/metrics", cs.access.RequireAuth(authcontract.Metrics), s.handleMetrics)
	engine.GET("/v1/capabilities", cs.access.RequireAuth(""), s.handleCapabilities)

	cs.clusterCtrl.RegisterPublicRoutes(engine)

	if s.cfg.AdminEnabled && strings.TrimSpace(s.cfg.AdminAddr) == "" {
		s.mountAdminRoutes(engine, cs, false)
	}

	mcp := cs.execCtrl.MCPHandler()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		engine.Handle(method, "/mcp", cs.access.RequireAuth(""), s.clusterForwardMiddleware(cs), cs.poolCtrl.ExecChannel(true, mcp))
	}

	reqAuth := cs.access.RequireAuth
	fwd := s.clusterForwardMiddleware(cs)
	execCh := cs.poolCtrl.ExecChannel
	engine.POST("/v1/exec", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleExec))
	engine.POST("/v1/exec/stream", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleStream))
	engine.POST("/v1/sessions", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleSessions))
	engine.GET("/v1/sessions", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleSessions))
	engine.GET("/v1/sessions/:id", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleSessions))
	engine.POST("/v1/sessions/:id/exec", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleSessions))
	engine.DELETE("/v1/sessions/:id", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleSessions))
	engine.POST("/v1/jobs", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleJobs))
	engine.GET("/v1/jobs", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleJobs))
	engine.GET("/v1/jobs/:id", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleJobs))
	engine.DELETE("/v1/jobs/:id", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleJobs))
	engine.GET("/v1/jobs/:id/output", reqAuth(authcontract.Execute), fwd, execCh(false, cs.execCtrl.HandleJobOutput))
	engine.POST("/v1/patch", reqAuth(authcontract.Write), fwd, execCh(true, cs.execCtrl.HandlePatch))
	engine.GET("/v1/terminal", reqAuth(authcontract.Execute), fwd, execCh(true, cs.execCtrl.HandleTerminal))
	engine.GET("/v1/text", reqAuth(authcontract.Read), httpx.SinglePathQuery, fwd, execCh(false, cs.execCtrl.HandleReadText))
	engine.PUT("/v1/text", reqAuth(authcontract.Write), httpx.SinglePathQuery, fwd, execCh(true, cs.execCtrl.HandleChangeText))
	engine.PATCH("/v1/text", reqAuth(authcontract.Write), httpx.SinglePathQuery, fwd, execCh(true, cs.execCtrl.HandleChangeText))
	engine.GET("/v1/list", reqAuth(authcontract.Read), fwd, execCh(false, cs.execCtrl.HandleList))

	cs.transferCtrl.RegisterRoutes(engine, fwd, execCh(false, cs.execCtrl.HandleDeletePath))

	engine.NoRoute(func(c *gin.Context) {
		httpx.Fail(c, s.log, sandbox.NotFound("not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		httpx.Fail(c, s.log, sandbox.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})
	return engine
}

func (s *Server) clusterForwardMiddleware(cs controllerSet) gin.HandlerFunc {
	if s.controller == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		if _, delegated := caller.Verified(c.Request.Context()); delegated {
			c.Next()
			return
		}
		id, err := cs.access.Identity(c)
		if err != nil {
			httpx.Fail(c, s.log, err)
			c.Abort()
			return
		}
		sh := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Runbox-Stateless")))
		route, err := s.controller.ResolveWithOptions(c.Request.Context(), middleware.Caller(c), id, sandbox.ResolveRequest{
			Isolation: strings.TrimSpace(c.GetHeader("X-Runbox-Isolation")),
			Stateless: sh == "1" || sh == "true",
		})
		if err != nil {
			httpx.Fail(c, s.log, err)
			c.Abort()
			return
		}
		if s.localNode != nil && route.NodeID == s.localNode.NodeID() {
			c.Next()
			return
		}
		targetURL, parseErr := url.Parse(route.Endpoint)
		if parseErr != nil || targetURL.Host == "" {
			httpx.Fail(c, s.log, sandbox.NewError(http.StatusBadGateway, "invalid_worker_endpoint", "invalid worker endpoint"))
			c.Abort()
			return
		}
		proxy := &httputil.ReverseProxy{
			FlushInterval: -1,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(targetURL)
				pr.Out.Header.Set("Authorization", "Bearer "+route.AccessToken)
				pr.Out.Header.Del("X-Runbox-Identity")
				pr.Out.Header.Del("X-Runbox-Namespace")
				pr.Out.Header.Del("X-Runbox-Group")
				pr.Out.Header.Del("X-Runbox-Principal")
				pr.Out.Header.Del("X-Runbox-Isolation")
				pr.Out.Header.Del("X-Runbox-Stateless")
			},
			ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
				httpx.Fail(c, s.log, sandbox.NewError(http.StatusBadGateway, "worker_unreachable", "assigned cluster worker unreachable"))
			},
		}
		proxy.ServeHTTP(c.Writer, c.Request)
		c.Abort()
	}
}

// AdminHandler builds a standalone management handler when an optional separate RUNBOX_ADMIN_ADDR listener is configured.
func (s *Server) AdminHandler() http.Handler {
	if !s.cfg.AdminEnabled {
		return http.NotFoundHandler()
	}
	s.mu.RLock()
	cs := s.buildControllersLocked()
	s.mu.RUnlock()

	engine := s.newBaseEngine()
	s.mountAdminRoutes(engine, cs, true)
	engine.NoRoute(func(c *gin.Context) {
		httpx.Fail(c, s.log, sandbox.NotFound("not found"))
	})
	return engine
}

func (s *Server) mountAdminRoutes(engine *gin.Engine, cs controllerSet, includeRootUI bool) {
	api := engine.Group("/admin/v1")
	api.GET("/openapi.json", cs.access.RequireAdmin(""), s.adminSpecification(cs.hasCluster))
	if s.cfg.AdminUIEnabled {
		uiPaths := []string{
			"/admin",
			"/admin/",
			"/admin/mark.svg",
			"/admin/SHADCN-ADMIN-LICENSE.txt", "/admin/MONACO-EDITOR-LICENSE.txt",
			"/admin/assets/:file",
		}
		if includeRootUI {
			uiPaths = append(uiPaths, "/", "/mark.svg", "/SHADCN-ADMIN-LICENSE.txt", "/MONACO-EDITOR-LICENSE.txt", "/assets/:file")
		}
		serve := admin.Serve
		if cs.hasCluster {
			serve = admin.ServeCluster
		}
		for _, path := range uiPaths {
			engine.GET(path, gin.WrapF(serve))
			engine.HEAD(path, gin.WrapF(serve))
		}
	}
	cs.transferCtrl.RegisterAdminStreams(api)
	cs.authCtrl.RegisterAdminRoutes(api)
	if s.assets != nil {
		ah := assetscontroller.Handler{Assets: s.assets, Groups: s.tokens, Log: s.log}
		if s.controller != nil {
			ah.Notify = s.controller.NotifyWorkers
		}
		ah.Register(api, cs.access)
	}
	cs.clusterCtrl.RegisterAdminRoutes(api)
	cs.policyCtrl.RegisterAdminRoutes(api)
}

func (s *Server) handleHealth(c *gin.Context) {
	httpx.WriteJSON(c, http.StatusOK, sandbox.Health{
		Status:        "healthy",
		Version:       s.cfg.Version,
		UptimeSeconds: int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleReady(c *gin.Context) {
	if err := s.readiness(c.Request.Context()); err != nil {
		httpx.WriteJSON(c, http.StatusServiceUnavailable, map[string]string{
			"status":  "not_ready",
			"message": "a required dependency is unavailable",
		})
		return
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) readiness(ctx context.Context) error {
	s.mu.RLock()
	worker := s.worker
	host := s.host
	pingState := s.pingState
	ephemeral := s.cache
	pool := s.pool
	s.mu.RUnlock()

	if worker != nil && !worker.Ready() {
		return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if !s.readyAt.IsZero() && time.Since(s.readyAt) < 2*time.Second {
		return s.readyErr
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if host != nil {
		s.readyErr = host.Ready(ctx)
	} else if pingState != nil {
		s.readyErr = pingState(ctx)
	} else {
		s.readyErr = nil
	}
	if s.readyErr == nil && ephemeral != nil {
		s.readyErr = ephemeral.Ping(ctx)
	}
	if s.readyErr == nil && pool != nil {
		s.readyErr = pool.Ready()
	}
	s.readyAt = time.Now()
	return s.readyErr
}

func (s *Server) handleMetrics(c *gin.Context) {
	s.metrics.write(c.Writer, s.cfg.Version, time.Since(s.started))
	if s.policy != nil && s.policy.Admission() != nil {
		snap := s.policy.Admission().Snapshot()
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_admitted_total counter\nrunbox_gateway_admitted_total %d\n", snap.Admitted)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_rejected_total counter\nrunbox_gateway_rejected_total %d\n", snap.Rejected)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_wait_seconds summary\nrunbox_gateway_wait_seconds_count %d\nrunbox_gateway_wait_seconds_sum %.6f\n", snap.Waited, float64(snap.WaitUS)/1e6)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_queued gauge\nrunbox_gateway_queued %d\n", snap.Queued)
	}
}

func (s *Server) handleCapabilities(c *gin.Context) {
	limits := s.cfg.Limits()
	if s.policy != nil {
		limits.RetentionSeconds = int64(s.policy.Admission().Snapshot().RetentionSeconds)
	}
	httpx.WriteJSON(c, http.StatusOK, sandbox.Capabilities{
		Role:     s.cfg.Role,
		Version:  s.cfg.Version,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Limits:   limits,
		Features: s.Features(),
	})
}
