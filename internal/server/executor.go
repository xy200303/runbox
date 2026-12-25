package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/execauth"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

// ExecutorOptions configures a stateless in-container runbox-exec server.
type ExecutorOptions struct {
	Verifier      *execauth.Verifier
	ContainerID   string
	OneShot       bool
	OnOneShotDone func()
}

// NewExecutor constructs an HTTP-over-UDS server for runbox-exec.
func NewExecutor(cfg config.Config, r *runner.Runner, opts ExecutorOptions, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	cfg.Role = "executor"
	cfg.AllowAnonymous = false
	cfg.Token, cfg.AdminToken = "", ""
	s := &Server{
		cfg:             cfg,
		runner:          r,
		cache:           cache.Memory(),
		log:             logger,
		started:         time.Now(),
		features:        detectFeatures(),
		metrics:         &metrics{},
		execVerifier:    opts.Verifier,
		execContainerID: opts.ContainerID,
		execOneShot:     opts.OneShot,
		onOneShotDone:   opts.OnOneShotDone,
	}
	if r != nil {
		s.features["identity_cgroup_v2"] = r.HasGroups()
		s.features["identity_network"] = r.ResourceCapabilities().Network
		s.features["gvisor"] = r.IsGVisor()
	}
	s.features["transfers"] = false
	s.features["presigned_urls"] = false
	s.handler = s.executorRoutes()
	return s
}

func (s *Server) executorRoutes() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = true
	_ = engine.SetTrustedProxies(nil)

	engine.Use(s.recovery(), s.securityHeaders(), s.accessLog())

	engine.GET("/health", s.handleHealth)
	engine.GET("/ready", s.handleReady)
	engine.GET("/v1/capabilities", s.requireAuth(""), s.handleCapabilities)

	internal := engine.Group("/internal/v1", s.requireExecControl())
	internal.GET("/state", s.handleExecState)
	internal.POST("/evict", s.handleExecEvict)
	internal.GET("/tasks", s.handleExecTasks)
	internal.POST("/tasks/:id/stop", s.handleExecStopTask)
	internal.POST("/policy", s.handleExecPolicy)

	guard := s.oneShotGuard()
	mcp := s.mcpHandler()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		engine.Handle(method, "/mcp", s.requireAuth(""), guard, mcp)
	}
	engine.POST("/v1/exec", s.requireAuth(auth.Execute), guard, s.handleExec)
	engine.POST("/v1/exec/stream", s.requireAuth(auth.Execute), guard, s.handleStream)
	engine.POST("/v1/sessions", s.requireAuth(auth.Execute), guard, s.handleSessions)
	engine.GET("/v1/sessions", s.requireAuth(auth.Execute), guard, s.handleSessions)
	engine.GET("/v1/sessions/:id", s.requireAuth(auth.Execute), guard, s.handleSessions)
	engine.POST("/v1/sessions/:id/exec", s.requireAuth(auth.Execute), guard, s.handleSessions)
	engine.DELETE("/v1/sessions/:id", s.requireAuth(auth.Execute), guard, s.handleSessions)
	engine.POST("/v1/jobs", s.requireAuth(auth.Execute), guard, s.handleJobs)
	engine.GET("/v1/jobs", s.requireAuth(auth.Execute), guard, s.handleJobs)
	engine.GET("/v1/jobs/:id", s.requireAuth(auth.Execute), guard, s.handleJobs)
	engine.DELETE("/v1/jobs/:id", s.requireAuth(auth.Execute), guard, s.handleJobs)
	engine.GET("/v1/jobs/:id/output", s.requireAuth(auth.Execute), guard, s.handleJobOutput)
	engine.POST("/v1/patch", s.requireAuth(auth.Write), guard, s.handlePatch)
	engine.GET("/v1/terminal", s.requireAuth(auth.Execute), guard, s.handleTerminal)
	engine.GET("/v1/text", s.requireAuth(auth.Read), singlePath, guard, s.handleReadText)
	engine.PUT("/v1/text", s.requireAuth(auth.Write), singlePath, guard, s.handleChangeText)
	engine.PATCH("/v1/text", s.requireAuth(auth.Write), singlePath, guard, s.handleChangeText)
	engine.DELETE("/v1/path", s.requireAuth(auth.Write), singlePath, guard, s.handleDeletePath)
	engine.GET("/v1/list", s.requireAuth(auth.Read), guard, s.handleList)

	engine.NoRoute(func(c *gin.Context) {
		s.fail(c, sandbox.NotFound("not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		s.fail(c, sandbox.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})
	return engine
}

func (s *Server) oneShotGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.execOneShot {
			c.Next()
			return
		}
		if !s.execConsumed.CompareAndSwap(false, true) {
			s.fail(c, sandbox.Conflict("one_shot_consumed", "ephemeral executor has already handled its single operation"))
			c.Abort()
			return
		}
		defer func() {
			if s.onOneShotDone != nil {
				go s.onOneShotDone()
			}
		}()
		c.Next()
	}
}

func (s *Server) requireExecControl() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, err := bearer(c)
		if err == nil {
			err = s.execVerifier.VerifyControl(raw)
		}
		if err != nil {
			s.fail(c, err)
			c.Abort()
			return
		}
		c.Next()
	}
}

func (s *Server) handleExecState(c *gin.Context) {
	state := s.runner.ActivitySnapshot()
	state.ContainerID = s.execContainerID
	state.OneShot = s.execOneShot
	state.Consumed = s.execConsumed.Load()
	writeJSON(c, http.StatusOK, state)
}

func (s *Server) handleExecEvict(c *gin.Context) {
	var req struct {
		IdentityHash string `json:"identity_hash"`
		UID          int    `json:"uid"`
		Force        bool   `json:"force"`
	}
	if err := decodeObject(c, &req); err != nil {
		s.fail(c, err)
		return
	}
	if err := s.runner.EvictWorkspace(c.Request.Context(), req.IdentityHash, req.UID, req.Force); err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, gin.H{"evicted": true})
}

func (s *Server) handleExecTasks(c *gin.Context) {
	nsFilter := c.Query("namespace")
	hasNS := len(c.Request.URL.Query()["namespace"]) > 0
	tasks := s.runner.Tasks(func(ns string) bool {
		if !hasNS {
			return true
		}
		return ns == nsFilter
	})
	writeJSON(c, http.StatusOK, gin.H{"tasks": tasks})
}

func (s *Server) handleExecStopTask(c *gin.Context) {
	task, err := s.runner.StopTask(c.Request.Context(), c.Param("id"), "host", requestID(c), func(_, _ string) bool {
		return true
	})
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, task)
}

func (s *Server) handleExecPolicy(c *gin.Context) {
	var req struct {
		Namespace    string               `json:"namespace"`
		IdentityHash string               `json:"identity_hash"`
		Values       sandbox.PolicyValues `json:"values"`
	}
	if err := decodeObject(c, &req); err != nil {
		s.fail(c, err)
		return
	}
	scope := resource.Scope{Namespace: req.Namespace, Key: req.IdentityHash}
	s.runner.Admission().Publish(scope, req.Values)
	c.Status(http.StatusNoContent)
}
