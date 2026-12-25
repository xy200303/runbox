package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) routes() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = true
	_ = engine.SetTrustedProxies(nil)

	engine.Use(s.recovery(), s.securityHeaders(), s.accessLog())

	engine.GET("/health", s.handleHealth)
	engine.GET("/ready", s.handleReady)
	engine.GET("/metrics", s.requireAuth(auth.Metrics), s.handleMetrics)
	engine.GET("/v1/capabilities", s.requireAuth(""), s.handleCapabilities)
	if s.cfg.Role == config.Controller {
		s.controllerRoutes(engine)
		return engine
	}
	if s.cfg.Role == config.Primary {
		s.controllerEndpoints(engine)
		engine.PUT("/cluster/v1/workspaces/import", s.handleWorkspaceImport)
	}
	if s.cfg.Role == config.Worker {
		engine.PUT("/cluster/v1/workspaces/import", s.handleWorkspaceImport)
	}
	mcp := s.mcpHandler()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		engine.Handle(method, "/mcp", s.requireAuth(""), s.execChannel(true, mcp))
	}
	engine.POST("/v1/exec", s.requireAuth(auth.Execute), s.execChannel(true, s.handleExec))
	engine.POST("/v1/exec/stream", s.requireAuth(auth.Execute), s.execChannel(true, s.handleStream))
	engine.POST("/v1/sessions", s.requireAuth(auth.Execute), s.execChannel(true, s.handleSessions))
	engine.GET("/v1/sessions", s.requireAuth(auth.Execute), s.execChannel(false, s.handleSessions))
	engine.GET("/v1/sessions/:id", s.requireAuth(auth.Execute), s.execChannel(false, s.handleSessions))
	engine.POST("/v1/sessions/:id/exec", s.requireAuth(auth.Execute), s.execChannel(true, s.handleSessions))
	engine.DELETE("/v1/sessions/:id", s.requireAuth(auth.Execute), s.execChannel(false, s.handleSessions))
	engine.POST("/v1/jobs", s.requireAuth(auth.Execute), s.execChannel(true, s.handleJobs))
	engine.GET("/v1/jobs", s.requireAuth(auth.Execute), s.execChannel(false, s.handleJobs))
	engine.GET("/v1/jobs/:id", s.requireAuth(auth.Execute), s.execChannel(false, s.handleJobs))
	engine.DELETE("/v1/jobs/:id", s.requireAuth(auth.Execute), s.execChannel(false, s.handleJobs))
	engine.GET("/v1/jobs/:id/output", s.requireAuth(auth.Execute), s.execChannel(false, s.handleJobOutput))
	engine.POST("/v1/patch", s.requireAuth(auth.Write), s.execChannel(true, s.handlePatch))
	engine.GET("/v1/terminal", s.requireAuth(auth.Execute), s.execChannel(true, s.handleTerminal))
	engine.GET("/v1/text", s.requireAuth(auth.Read), singlePath, s.execChannel(false, s.handleReadText))
	engine.PUT("/v1/text", s.requireAuth(auth.Write), singlePath, s.execChannel(true, s.handleChangeText))
	engine.PATCH("/v1/text", s.requireAuth(auth.Write), singlePath, s.execChannel(true, s.handleChangeText))
	if !s.cfg.AllowAnonymous {
		engine.POST("/v1/transfers", s.requireAuth(""), s.createTransfer)
		engine.OPTIONS("/v1/path", s.transferPreflight)
	}
	engine.PUT("/v1/path", s.pathAuth(auth.Write), singlePath, s.handleUpload)
	engine.POST("/v1/files/batch", s.requireAuth(auth.Write), s.handleUploadBatch)
	engine.GET("/v1/path", s.pathAuth(auth.Read), singlePath, s.handlePath)
	engine.DELETE("/v1/path", s.requireAuth(auth.Write), singlePath, s.execChannel(false, s.handleDeletePath))
	engine.HEAD("/v1/path", s.requireAuth(auth.Read), singlePath, s.handlePath)
	engine.GET("/v1/list", s.requireAuth(auth.Read), s.execChannel(false, s.handleList))
	engine.GET("/v1/archive", s.requireAuth(auth.Read), s.handleBatchDownload)
	engine.DELETE("/v1/workspace", s.requireAuth(auth.DeleteWorkspace), s.handleDeleteWorkspace)

	engine.NoRoute(func(c *gin.Context) {
		s.fail(c, sandbox.NotFound("not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		s.fail(c, sandbox.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})

	return engine
}
