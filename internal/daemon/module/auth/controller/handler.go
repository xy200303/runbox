// Package controller exposes Admin session login and business space token management routes.
package controller

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/daemon/middleware"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/auth/dto"
	"github.com/xy200303/runbox/internal/daemon/module/auth/service"
	clustercontract "github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Handler struct {
	cfg      config.Config
	tokens   *service.Service
	sessions *service.SessionManager
	access   *middleware.Access
	pool     poolcontract.Manager
	cluster  clustercontract.ControlPlane
	log      *slog.Logger
}

func New(
	cfg config.Config,
	tokens *service.Service,
	sessions *service.SessionManager,
	access *middleware.Access,
	pool poolcontract.Manager,
	cluster clustercontract.ControlPlane,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		cfg:      cfg,
		tokens:   tokens,
		sessions: sessions,
		access:   access,
		pool:     pool,
		cluster:  cluster,
		log:      logger,
	}
}

func (h *Handler) VerifySession(c *gin.Context) (contract.Token, error) {
	tok, _, _, err := h.sessions.Verify(c.Request)
	return tok, err
}

func (h *Handler) RegisterAdminRoutes(api *gin.RouterGroup) {
	require := h.access.RequireAdmin
	if h.cfg.AdminUIEnabled && h.sessions != nil {
		api.POST("/session", h.loginLimit, require(""), h.login)
		api.GET("/session", h.currentSession)
		api.DELETE("/session", h.logout)
	}
	api.GET("/tokens", require(contract.TokensRead), h.listTokens)
	api.POST("/tokens", require(contract.TokensWrite), h.createToken)
	api.PATCH("/tokens/:id", require(contract.TokensWrite), h.updateToken)
	api.POST("/tokens/:id/rotate", require(contract.TokensWrite), h.rotateToken)
	api.DELETE("/tokens/:id", require(contract.TokensWrite), h.revokeToken)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, raw string, age int) {
	name := service.SessionCookieHTTP
	secure := false
	if service.IsHTTPSRequest(r) {
		name = service.SessionCookieHTTPS
		secure = true
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    raw,
		Path:     "/",
		MaxAge:   age,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (h *Handler) loginLimit(c *gin.Context) {
	if err := h.sessions.CheckLoginLimit(c.Request.Context(), c.Request, c.ClientIP()); err != nil {
		if apiErr, ok := err.(*sandbox.Error); ok && apiErr.Status == 429 {
			c.Header("Retry-After", "60")
		}
		httpx.Fail(c, h.log, err)
		c.Abort()
	}
}

func (h *Handler) sessionResponse(c *gin.Context, t contract.Token, sess service.SessionData) {
	httpx.WriteJSON(c, http.StatusOK, dto.SessionView{
		Role:           h.cfg.Role,
		Cluster:        h.cluster != nil,
		Version:        h.cfg.Version,
		GrantExpiresAt: t.ExpiresAt,
		TokenID:        t.ID,
		Permissions:    t.Permissions,
		Namespaces:     t.Namespaces,
		CSRFToken:      sess.CSRF,
		ExpiresAt:      sess.ExpiresAt,
	})
}

func (h *Handler) login(c *gin.Context) {
	tok := middleware.Caller(c)
	raw, sess, maxAge, err := h.sessions.Create(c.Request.Context(), tok)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	setSessionCookie(c.Writer, c.Request, raw, maxAge)
	h.sessionResponse(c, tok, sess)
}

func (h *Handler) currentSession(c *gin.Context) {
	tok, sess, _, err := h.sessions.Verify(c.Request)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	h.sessionResponse(c, tok, sess)
}

func (h *Handler) logout(c *gin.Context) {
	_, _, key, err := h.sessions.Verify(c.Request)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if err := h.sessions.Destroy(c.Request.Context(), key); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	setSessionCookie(c.Writer, c.Request, "", -1)
	c.Status(http.StatusNoContent)
}

func (h *Handler) listTokens(c *gin.Context) {
	actor := middleware.Caller(c)
	tokens, err := h.tokens.List(c.Request.Context(), actor)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.cluster != nil && actor.Has(contract.NodesRead) {
		if err := h.cluster.Revocations(c.Request.Context(), tokens); err != nil {
			httpx.Fail(c, h.log, sandbox.NewError(503, "unavailable", "temporary state is unavailable"))
			return
		}
	}
	if tokens == nil {
		tokens = []contract.Token{}
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"tokens": tokens})
}

func (h *Handler) createToken(c *gin.Context) {
	var grant contract.Grant
	if err := httpx.DecodeStrictJSON(c, 64<<10, &grant); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	cred, err := h.tokens.Create(c.Request.Context(), middleware.Caller(c), httpx.RequestID(c), grant)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusCreated, cred)
}

func (h *Handler) updateToken(c *gin.Context) {
	var patch sandbox.SpacePatch
	if err := httpx.DecodeStrictJSON(c, 64<<10, &patch); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	updated, err := h.tokens.UpdateSpace(c.Request.Context(), middleware.Caller(c), httpx.RequestID(c), c.Param("id"), patch)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.pool != nil && updated.Name != "" {
		h.pool.EvictSpace(c.Request.Context(), updated.Name)
	}
	httpx.WriteJSON(c, http.StatusOK, updated)
}

func (h *Handler) rotateToken(c *gin.Context) {
	cred, err := h.tokens.Rotate(c.Request.Context(), middleware.Caller(c), httpx.RequestID(c), c.Param("id"))
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.cluster != nil {
		h.cluster.NotifyWorkers()
	}
	httpx.WriteJSON(c, http.StatusOK, cred)
}

func (h *Handler) revokeToken(c *gin.Context) {
	idOrName := c.Param("id")
	actor := middleware.Caller(c)
	var spaceName string
	if h.tokens != nil {
		if _, ok := h.tokens.LookupSpace(idOrName); ok {
			spaceName = idOrName
		} else if rows, lErr := h.tokens.List(c.Request.Context(), actor); lErr == nil {
			for _, r := range rows {
				if r.ID == idOrName && r.RevokedAt == nil && !r.IsMaster {
					spaceName = r.Name
					break
				}
			}
		}
	}
	if err := h.tokens.Revoke(c.Request.Context(), actor, httpx.RequestID(c), idOrName); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.pool != nil && spaceName != "" {
		h.pool.EvictSpace(c.Request.Context(), spaceName)
	}
	if h.cluster != nil {
		h.cluster.NotifyWorkers()
	}
	c.Status(http.StatusNoContent)
}
