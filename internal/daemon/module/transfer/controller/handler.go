// Package controller serves bare-disk workspace file uploads, downloads, archives, and presigned URLs.
package controller

import (
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	clustercontract "github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	"github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	execcontroller "github.com/xy200303/runbox/internal/executor/controller"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Metrics struct {
	UploadBytes      *atomic.Int64
	DownloadBytes    *atomic.Int64
	WorkspaceDeletes *atomic.Int64
}

type Handler struct {
	cfg      config.Config
	svc      *service.Service
	execCtrl *execcontroller.Handler
	access   *middleware.Access
	tokens   authcontract.Authenticator
	pool     poolcontract.Manager
	metrics  Metrics
	log      *slog.Logger
}

func New(
	cfg config.Config,
	svc *service.Service,
	execCtrl *execcontroller.Handler,
	access *middleware.Access,
	tokens authcontract.Authenticator,
	pool poolcontract.Manager,
	metrics Metrics,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		cfg:      cfg,
		svc:      svc,
		execCtrl: execCtrl,
		access:   access,
		tokens:   tokens,
		pool:     pool,
		metrics:  metrics,
		log:      logger,
	}
}

func (h *Handler) RegisterRoutes(engine *gin.Engine, forward gin.HandlerFunc, deletePathHandler gin.HandlerFunc) {
	if forward == nil {
		forward = func(c *gin.Context) { c.Next() }
	}
	if !h.cfg.AllowAnonymous {
		engine.POST("/v1/transfers", h.access.RequireAuth(""), forward, h.createTransfer)
		engine.OPTIONS("/v1/path", h.transferPreflight)
	}
	engine.PUT("/v1/path", h.pathAuth(authcontract.Write), httpx.SinglePathQuery, forward, h.handleUpload)
	engine.POST("/v1/files/batch", h.access.RequireAuth(authcontract.Write), forward, h.handleUploadBatch)
	engine.GET("/v1/path", h.pathAuth(authcontract.Read), httpx.SinglePathQuery, forward, h.handlePath)
	engine.HEAD("/v1/path", h.access.RequireAuth(authcontract.Read), httpx.SinglePathQuery, forward, h.handlePath)
	engine.DELETE("/v1/path", h.access.RequireAuth(authcontract.Write), httpx.SinglePathQuery, forward, deletePathHandler)
	engine.GET("/v1/archive", h.access.RequireAuth(authcontract.Read), forward, h.handleBatchDownload)
	engine.DELETE("/v1/workspace", h.access.RequireAuth(authcontract.DeleteWorkspace), forward, h.handleDeleteWorkspace)
}

// RegisterAdminStreams mounts signed-only aliases on the Admin listener.
// Standalone and local workspaces need no public data port for Admin transfers.
func (h *Handler) RegisterAdminStreams(api *gin.RouterGroup) {
	if h.svc == nil {
		return
	}
	api.PUT("/path", h.signedAdminPath(authcontract.Write), httpx.SinglePathQuery, h.handleUpload)
	api.GET("/path", h.signedAdminPath(authcontract.Read), httpx.SinglePathQuery, h.handlePath)
}

func (h *Handler) signedAdminPath(permission string) gin.HandlerFunc {
	return func(c *gin.Context) {
		q, err := url.ParseQuery(c.Request.URL.RawQuery)
		if err != nil {
			c.Abort()
			httpx.Fail(c, h.log, sandbox.BadRequest("invalid path query"))
			return
		}
		raw, err := h.svc.VerifySignedURL(c.Request, q, "/admin")
		if err == nil {
			err = h.consumeTransfer(c, raw, permission, q.Get("path"))
		}
		if err != nil {
			c.Abort()
			httpx.Fail(c, h.log, err)
			return
		}
		c.Next()
	}
}

func (h *Handler) createTransfer(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var req struct {
		sandbox.TransferRequest
		Presign bool `json:"presign"`
	}
	if err := httpx.DecodeStrictJSON(c, 64<<10, &req); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var key string
	if subject, ok := caller.Verified(c.Request.Context()); ok {
		key = subject.Key()
	} else {
		key, err = id.CanonicalKey()
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
	}
	out, err := h.svc.IssueTransfer(
		c.Request.Context(),
		key,
		id.Group,
		id.Namespace,
		middleware.Caller(c),
		req.TransferRequest,
		req.Presign,
		h.cfg.AdvertiseURL,
	)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusCreated, out)
}

func (h *Handler) transferPreflight(c *gin.Context) {
	origin := c.GetHeader("Origin")
	method := c.GetHeader("Access-Control-Request-Method")
	if len(c.Request.Header.Values("Origin")) != 1 || !service.ValidHTTPSOrigin(origin) || service.TransferPermission(method) == "" {
		httpx.Fail(c, h.log, sandbox.Forbidden("invalid transfer preflight"))
		return
	}
	c.Header("Vary", "Origin, Access-Control-Request-Method, Access-Control-Request-Headers")
	c.Header("Access-Control-Allow-Origin", origin)
	c.Header("Access-Control-Allow-Methods", method)
	c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Range")
	c.Header("Access-Control-Max-Age", "300")
	c.Status(http.StatusNoContent)
}

func (h *Handler) pathAuth(permission string) gin.HandlerFunc {
	normal := h.access.RequireAuth(permission)
	return func(c *gin.Context) {
		q, err := url.ParseQuery(c.Request.URL.RawQuery)
		fields := strings.Fields(c.GetHeader("Authorization"))
		var raw string
		switch {
		case err != nil:
			err = sandbox.BadRequest("invalid path query")
		case q.Has("signature") || q.Has("expires") || q.Has("id"):
			raw, err = h.svc.VerifySignedURL(c.Request, q, h.cfg.AdvertiseURL)
		case len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") && strings.HasPrefix(fields[1], service.TransferPrefix) && len(c.Request.Header.Values("Authorization")) == 1:
			if len(q) != 1 || len(q["path"]) != 1 {
				err = sandbox.BadRequest("expected exactly one path")
			} else {
				raw = fields[1]
			}
		default:
			normal(c)
			return
		}
		if err == nil {
			err = h.consumeTransfer(c, raw, permission, q.Get("path"))
		}
		if err != nil {
			c.Abort()
			httpx.Fail(c, h.log, err)
			return
		}
		c.Next()
	}
}

func (h *Handler) consumeTransfer(c *gin.Context, raw, permission, relPath string) error {
	ctx := c.Request.Context()
	g, err := h.svc.TakeTransfer(ctx, raw)
	if err != nil {
		return err
	}
	hdr := c.Request.Header
	if _, err = sandbox.NormalizeRel(relPath); err != nil {
		return err
	}
	if c.Request.Method != g.Method || relPath != g.Path || permission != service.TransferPermission(g.Method) ||
		len(hdr.Values("Origin")) > 1 || hdr.Get("Origin") != g.Origin || (g.Origin != "" && !service.ValidHTTPSOrigin(g.Origin) && !(g.Admin && middleware.AdminOrigin(c.Request, h.cfg.TLSCert))) ||
		len(hdr.Values("Range")) > 1 || strings.Contains(hdr.Get("Range"), ",") {
		return sandbox.Forbidden("request outside transfer scope")
	}
	var parent authcontract.Token
	var nodeAuth clustercontract.NodeAuthorizer
	if h.access.Worker != nil {
		nodeAuth = h.access.Worker
	} else if h.access.LocalNode != nil && !g.Admin && strings.HasPrefix(g.Parent, "tok_") {
		nodeAuth = h.access.LocalNode
	}
	if nodeAuth != nil {
		err = nodeAuth.CheckTransfer(ctx, g.Parent, g.Subject, g.Namespace)
		parent = authcontract.Token{
			Grant: authcontract.Grant{
				Purpose:     authcontract.Business,
				Permissions: []string{permission},
			},
		}
	} else if h.tokens != nil && g.Admin {
		if h.access.LocalNode != nil {
			if err = h.access.LocalNode.CheckTransfer(ctx, g.Parent, g.Subject, g.Namespace); err != nil {
				return err
			}
		}
		parent, err = h.tokens.ResumeByID(g.Parent, authcontract.Admin)
		if err == nil && (!parent.Has(authcontract.Monitor) || !parent.Has(authcontract.Read)) {
			return sandbox.Forbidden("transfer no longer permitted")
		}
	} else if h.tokens != nil {
		parent, err = h.tokens.Resume(g.Parent, authcontract.Business)
	} else {
		err = sandbox.Unauthorized("authentication unavailable")
	}
	if err != nil {
		return err
	}
	if !parent.Has(permission) || !parent.Allows(g.Namespace) || (g.Group != "" && !parent.AllowsGroup(g.Group)) {
		return sandbox.Forbidden("transfer no longer permitted")
	}
	ctx, err = caller.WithVerifiedGroup(ctx, g.Subject, g.Group, g.Namespace, g.MaxBytes)
	if err != nil {
		return err
	}
	if g.Admin {
		c.Header("Cache-Control", "no-store")
		if g.Method == http.MethodPut {
			ctx = caller.WithCreateOnly(ctx)
		}
	}
	if g.Group != "" && g.Group != authcontract.DefaultGroup && h.tokens != nil {
		if grp, ok := h.tokens.LookupGroup(g.Group); ok {
			ctx = caller.WithSpace(ctx, grp.GroupSpec)
			middleware.SetResolvedGroup(c, grp)
		}
	} else if !g.Admin && !parent.IsMaster && parent.Name != "" && parent.Name != authcontract.DefaultGroup {
		ctx = caller.WithSpace(ctx, parent.SpaceSpec)
	}
	c.Request = c.Request.WithContext(ctx)
	middleware.SetCaller(c, parent)
	if _, err = h.access.Identity(c); err != nil {
		return err
	}
	if g.Origin != "" {
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Allow-Origin", g.Origin)
		c.Header("Access-Control-Expose-Headers", "Content-Disposition, Content-Range, Accept-Ranges")
	}
	return nil
}

func (h *Handler) handleUpload(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if typ, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type")); typ != "application/octet-stream" {
		httpx.Fail(c, h.log, sandbox.UnsupportedMediaType("expected application/octet-stream"))
		return
	}
	data := http.MaxBytesReader(c.Writer, c.Request.Body, h.cfg.MaxRequestBytes)
	file, created, err := h.execCtrl.WriteUpload(c, id, c.Query("path"), data, c.Request.ContentLength)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(c, status, file)
}

func (h *Handler) handleUploadBatch(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.cfg.MaxRequestBytes)
	files, _, err := h.execCtrl.ReceiveMultipart(c, id, false)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]any{"files": files})
}

func (h *Handler) handlePath(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	reader, name, err := h.svc.OpenPath(c.Request.Context(), id, c.Query("path"))
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var addDown func(int64)
	if h.metrics.DownloadBytes != nil {
		addDown = func(n int64) { h.metrics.DownloadBytes.Add(n) }
	}
	httpx.ServeDownload(c, h.log, name, reader, addDown)
}

func (h *Handler) handleBatchDownload(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(values["path"]) == 0 {
		httpx.Fail(c, h.log, sandbox.BadRequest("expected archive paths"))
		return
	}
	for _, rel := range values["path"] {
		if _, err := sandbox.NormalizeRel(rel); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
	}
	c.Header("Content-Type", "application/x-tar")
	c.Header("Content-Disposition", httpx.AttachmentHeader("runbox-files.tar"))
	written, err := h.svc.Archive(c.Request.Context(), id, values["path"], c.Writer)
	if h.metrics.DownloadBytes != nil {
		h.metrics.DownloadBytes.Add(written)
	}
	if err != nil {
		if c.Writer.Written() {
			panic(http.ErrAbortHandler)
		}
		c.Writer.Header().Del("Content-Disposition")
		c.Writer.Header().Del("Content-Type")
		httpx.Fail(c, h.log, err)
	}
}

func (h *Handler) handleDeleteWorkspace(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.pool != nil {
		if hostID, prepErr := h.svc.PrepareHostIdentity(c.Request.Context(), id, false); prepErr == nil {
			evictErr := h.pool.EvictIdentity(c.Request.Context(), hostID.Key, hostID.UID, false)
			hostID.Release()
			if evictErr != nil {
				httpx.Fail(c, h.log, evictErr)
				return
			}
		}
	}
	if err := h.svc.DeleteWorkspace(c.Request.Context(), id); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.metrics.WorkspaceDeletes != nil {
		h.metrics.WorkspaceDeletes.Add(1)
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
