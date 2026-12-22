package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/console"
	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/sdk/go"
)

// AdminHandler is mounted only on the dedicated management listener.
func (s *Server) AdminHandler() http.Handler {
	if !s.cfg.AdminEnabled {
		return http.NotFoundHandler()
	}
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	_ = engine.SetTrustedProxies(nil)
	engine.Use(s.recovery(), s.securityHeaders(), s.accessLog())
	api := engine.Group("/admin/v1")
	require := func(permission string) gin.HandlerFunc { return s.authorize(auth.Admin, permission) }
	api.GET("/openapi.json", require(""), s.adminSpecification())
	if s.cfg.ConsoleEnabled {
		for _, path := range []string{"/", "/mark.svg", "/SHADCN-ADMIN-LICENSE.txt", "/assets/:file"} {
			engine.GET(path, gin.WrapF(console.Serve))
			engine.HEAD(path, gin.WrapF(console.Serve))
		}
		api.POST("/session", s.loginLimit, require(""), s.login)
		api.GET("/session", s.currentSession)
		api.DELETE("/session", s.logout)
	}
	if s.controller != nil {
		s.clusterAdmin(api)
	} else {
		api.GET("/events", require(auth.Monitor), s.monitorEvents)
	}
	s.policyRoutes(api)
	api.GET("/overview", require(auth.Monitor), s.getOverview)
	api.GET("/namespaces", require(auth.Monitor), s.getNamespaces)
	api.GET("/identities", require(auth.Monitor), s.getIdentities)
	api.GET("/tasks", require(auth.Monitor), s.getTasks)
	api.POST("/tasks/:id/stop", require(auth.StopTasks), s.stopTask)
	api.GET("/tokens", require(auth.TokensRead), s.listTokens)
	api.POST("/tokens", require(auth.TokensWrite), s.createToken)
	api.POST("/tokens/:id/rotate", require(auth.TokensWrite), s.rotateToken)
	api.DELETE("/tokens/:id", require(auth.TokensWrite), s.revokeToken)
	api.GET("/audit", require(auth.AuditRead), s.listAudit)
	api.POST("/settings/preview", require(auth.SettingsRead), s.previewCleanup)
	api.GET("/settings", require(auth.SettingsRead), s.getSettings)
	api.PATCH("/settings", require(auth.Settings), s.updateSettings)
	return engine
}

func requestID(c *gin.Context) string { return c.Writer.Header().Get("X-Request-Id") }

func decodeObject(c *gin.Context, to any) error {
	return decodeLimited(c, to, 64<<10)
}

func decodeLimited(c *gin.Context, to any, limit int64) error {
	if !strings.EqualFold(c.ContentType(), "application/json") {
		return sandbox.UnsupportedMediaType("application/json is required")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(to); err != nil {
		return sandbox.BadRequest("invalid request body")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return sandbox.BadRequest("expected a single object")
	}
	return nil
}

func (s *Server) listTokens(c *gin.Context) {
	tokens, err := s.tokens.List(c.Request.Context(), caller(c))
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.controller != nil && caller(c).Has(auth.NodesRead) {
		if err := s.controller.Revocations(c.Request.Context(), tokens); err != nil {
			s.fail(c, unavailable())
			return
		}
	}
	writeJSON(c, http.StatusOK, gin.H{"tokens": tokens})
}
func (s *Server) createToken(c *gin.Context) {
	var grant auth.Grant
	if err := decodeObject(c, &grant); err != nil {
		s.fail(c, err)
		return
	}
	cred, err := s.tokens.Create(c.Request.Context(), caller(c), requestID(c), grant)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusCreated, cred)
}
func (s *Server) rotateToken(c *gin.Context) {
	cred, err := s.tokens.Rotate(c.Request.Context(), caller(c), requestID(c), c.Param("id"))
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.controller != nil {
		s.controller.NotifyWorkers()
	}
	writeJSON(c, http.StatusOK, cred)
}
func (s *Server) revokeToken(c *gin.Context) {
	if err := s.tokens.Revoke(c.Request.Context(), caller(c), requestID(c), c.Param("id")); err != nil {
		s.fail(c, err)
		return
	}
	if s.controller != nil {
		s.controller.NotifyWorkers()
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) listAudit(c *gin.Context) {
	events, err := s.tokens.Audit(c.Request.Context(), caller(c))
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, gin.H{"events": events})
}

type cleanupRequest struct {
	RetentionSeconds int `json:"retention_seconds"`
}

func (s *Server) previewCleanup(c *gin.Context) {
	var req cleanupRequest
	if err := decodeObject(c, &req); err != nil {
		s.fail(c, err)
		return
	}
	if req.RetentionSeconds < 1 || int64(req.RetentionSeconds) > 9223372036 {
		s.fail(c, sandbox.BadRequest("invalid retention_seconds"))
		return
	}
	if s.controller != nil {
		result, err := s.controller.PreviewCleanup(c.Request.Context(), req.RetentionSeconds)
		if err != nil {
			s.fail(c, err)
			return
		}
		writeJSON(c, 200, result)
		return
	}
	writeJSON(c, 200, s.runner.PreviewCleanup(req.RetentionSeconds))
}

func (s *Server) getSettings(c *gin.Context) {
	s.writeSettings(c, s.policy.View())
}
func (s *Server) updateSettings(c *gin.Context) {
	var patch map[string]*int
	if err := decodeObject(c, &patch); err != nil {
		s.fail(c, err)
		return
	}
	view, err := s.policy.Update(c.Request.Context(), caller(c).ID, requestID(c), patch)
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.controller != nil {
		s.controller.NotifyWorkers()
	}
	s.writeSettings(c, view)
}

func (s *Server) writeSettings(c *gin.Context, view settings.View) {
	writeJSON(c, http.StatusOK, struct {
		settings.View
		Volume resource.Volume `json:"volume"`
	}{view, view.Effective.Volume(s.cfg.Root)})
}
