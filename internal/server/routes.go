package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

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
	engine.GET("/metrics", s.requireAuth(), s.handleMetrics)
	engine.GET("/v1/capabilities", s.requireAuth(), s.handleCapabilities)
	mcp := s.mcpHandler()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		engine.Handle(method, "/mcp", s.requireAuth(), mcp)
	}
	engine.POST("/v1/exec", s.requireAuth(), s.handleExec)
	engine.POST("/v1/exec/stream", s.requireAuth(), s.handleStream)
	engine.POST("/v1/jobs", s.requireAuth(), s.handleJobs)
	engine.GET("/v1/jobs", s.requireAuth(), s.handleJobs)
	engine.GET("/v1/jobs/:id", s.requireAuth(), s.handleJobs)
	engine.DELETE("/v1/jobs/:id", s.requireAuth(), s.handleJobs)
	engine.GET("/v1/jobs/:id/output", s.requireAuth(), s.handleJobOutput)
	engine.POST("/v1/patch", s.requireAuth(), s.handlePatch)
	engine.GET("/v1/terminal", s.requireAuth(), s.handleTerminal)
	engine.GET("/v1/text", s.requireAuth(), s.handleReadText)
	engine.PUT("/v1/text", s.requireAuth(), s.handleChangeText)
	engine.PATCH("/v1/text", s.requireAuth(), s.handleChangeText)
	engine.POST("/v1/files", s.requireAuth(), s.handleUpload)
	engine.POST("/v1/files/batch", s.requireAuth(), s.handleUploadBatch)
	engine.GET("/v1/path", s.requireAuth(), s.handlePath)
	engine.DELETE("/v1/path", s.requireAuth(), s.handleDeletePath)
	engine.HEAD("/v1/path", s.requireAuth(), s.handlePath)
	engine.GET("/v1/list", s.requireAuth(), s.handleList)
	engine.GET("/v1/archive", s.requireAuth(), s.handleBatchDownload)
	engine.DELETE("/v1/workspace", s.requireAuth(), s.handleDeleteWorkspace)

	engine.NoRoute(func(c *gin.Context) {
		s.fail(c, sandbox.NotFound("not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		s.fail(c, sandbox.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})

	return engine
}
