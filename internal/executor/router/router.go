// Package router mounts the stateless in-container UDS routes for runbox-exec.
package router

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/executor/controller"
	"github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	"github.com/xy200303/runbox/internal/shared/protocol"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const permsKey = "runbox.exec.perms"

// Options configures a container executor router.
type Options struct {
	ContainerID   string
	OneShot       bool
	OnOneShotDone func()
}

// New constructs an HTTP-over-UDS handler for runbox-exec.
func New(cfg config.Config, svc *service.Service, opts Options, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	cfg.Role = "executor"
	cfg.AllowAnonymous = false
	cfg.AdminEnabled = false
	cfg.Token = ""

	consumed := &atomic.Bool{}
	resolve := func(c *gin.Context) (sandbox.Identity, caller.Permissions, error) {
		p, _ := c.Get(permsKey)
		perms, _ := p.(caller.Permissions)
		sub, ok := caller.Verified(c.Request.Context())
		if !ok {
			return sandbox.Identity{}, perms, sandbox.Unauthorized("missing delegated identity")
		}
		return sandbox.Identity{Group: sub.Group(), Namespace: sub.Namespace()}, perms, nil
	}

	h := controller.New(cfg, svc, resolve, controller.Options{
		ContainerID: opts.ContainerID,
		OneShot:     opts.OneShot,
		Consumed:    consumed,
	}, logger)

	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = true
	_ = engine.SetTrustedProxies(nil)

	engine.Use(httpx.Recovery(logger), httpx.SecurityHeaders(), httpx.AccessLog(logger, nil))

	engine.GET("/health", h.HandleHealth)
	engine.GET("/ready", h.HandleReady)

	auth := func(permission string) gin.HandlerFunc {
		return requireExecAuth(opts.ContainerID, permission, logger)
	}
	guard := oneShotGuard(opts.OneShot, consumed, opts.OnOneShotDone, logger)

	engine.GET("/v1/capabilities", auth(""), h.HandleCapabilities)

	internal := engine.Group("/internal/v1")
	internal.GET("/measurements", h.HandleMeasurements)
	internal.GET("/state", h.HandleExecState)
	internal.POST("/evict", h.HandleExecEvict)
	internal.GET("/tasks", h.HandleExecTasks)
	internal.POST("/tasks/:id/stop", h.HandleExecStopTask)
	internal.POST("/policy", h.HandleExecPolicy)

	mcp := h.MCPHandler()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		engine.Handle(method, "/mcp", auth(""), guard, mcp)
	}
	engine.POST("/v1/exec", auth(protocol.PermExecute), guard, h.HandleExec)
	engine.POST("/v1/exec/stream", auth(protocol.PermExecute), guard, h.HandleStream)
	engine.POST("/v1/sessions", auth(protocol.PermExecute), guard, h.HandleSessions)
	engine.GET("/v1/sessions", auth(protocol.PermExecute), guard, h.HandleSessions)
	engine.GET("/v1/sessions/:id", auth(protocol.PermExecute), guard, h.HandleSessions)
	engine.POST("/v1/sessions/:id/exec", auth(protocol.PermExecute), guard, h.HandleSessions)
	engine.DELETE("/v1/sessions/:id", auth(protocol.PermExecute), guard, h.HandleSessions)
	engine.POST("/v1/jobs", auth(protocol.PermExecute), guard, h.HandleJobs)
	engine.GET("/v1/jobs", auth(protocol.PermExecute), guard, h.HandleJobs)
	engine.GET("/v1/jobs/:id", auth(protocol.PermExecute), guard, h.HandleJobs)
	engine.DELETE("/v1/jobs/:id", auth(protocol.PermExecute), guard, h.HandleJobs)
	engine.GET("/v1/jobs/:id/output", auth(protocol.PermExecute), guard, h.HandleJobOutput)
	engine.POST("/v1/patch", auth(protocol.PermWrite), guard, h.HandlePatch)
	engine.GET("/v1/terminal", auth(protocol.PermExecute), guard, h.HandleTerminal)
	engine.GET("/v1/text", auth(protocol.PermRead), httpx.SinglePathQuery, guard, h.HandleReadText)
	engine.PUT("/v1/text", auth(protocol.PermWrite), httpx.SinglePathQuery, guard, h.HandleChangeText)
	engine.PATCH("/v1/text", auth(protocol.PermWrite), httpx.SinglePathQuery, guard, h.HandleChangeText)
	engine.DELETE("/v1/path", auth(protocol.PermWrite), httpx.SinglePathQuery, guard, h.HandleDeletePath)
	engine.GET("/v1/list", auth(protocol.PermRead), guard, h.HandleList)

	engine.NoRoute(func(c *gin.Context) {
		httpx.Fail(c, logger, sandbox.NotFound("not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		httpx.Fail(c, logger, sandbox.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})
	return engine
}

func requireExecAuth(containerID, permission string, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		hdr := c.Request.Header
		q := c.Request.URL.Query()
		if len(hdr.Values("X-Runbox-Identity"))+len(hdr.Values("X-Runbox-Namespace"))+len(hdr.Values("X-Runbox-Group"))+len(hdr.Values("X-Runbox-Principal")) != 0 ||
			q.Has("identity") || q.Has("namespace") || q.Has("group") || q.Has("identity_hash") {
			httpx.Fail(c, logger, sandbox.Forbidden("cannot override delegated identity"))
			c.Abort()
			return
		}
		sub := strings.TrimSpace(hdr.Get(protocol.HeaderExecSubject))
		if !sandbox.ValidKey(sub) {
			httpx.Fail(c, logger, sandbox.Unauthorized("missing or invalid X-Runbox-Exec-Subject"))
			c.Abort()
			return
		}
		grp := strings.TrimSpace(hdr.Get(protocol.HeaderExecGroup))
		ns := strings.TrimSpace(hdr.Get(protocol.HeaderExecNamespace))
		var uid int
		if rawUID := strings.TrimSpace(hdr.Get(protocol.HeaderExecUID)); rawUID != "" {
			parsedUID, parseErr := strconv.Atoi(rawUID)
			if parseErr != nil || parsedUID < 0 {
				httpx.Fail(c, logger, sandbox.BadRequest("invalid X-Runbox-Exec-UID"))
				c.Abort()
				return
			}
			uid = parsedUID
		}
		delegatedCtx, err := caller.WithDelegatedGroup(c.Request.Context(), sub, grp, ns, uid, 0)
		if err != nil {
			httpx.Fail(c, logger, err)
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(delegatedCtx)
		permsList := []string{protocol.PermRead, protocol.PermWrite, protocol.PermExecute, "workspace.delete"}
		if rawPerms := strings.TrimSpace(hdr.Get(protocol.HeaderExecPermissions)); rawPerms != "" {
			permsList = strings.Split(rawPerms, ",")
		}
		perms := caller.Permissions{
			ID:          containerID,
			Permissions: permsList,
		}
		if ns != "" {
			perms.Namespaces = []string{ns}
		}
		if permission != "" && !perms.Has(permission) {
			httpx.Fail(c, logger, sandbox.Forbidden("insufficient permissions"))
			c.Abort()
			return
		}
		c.Set(permsKey, perms)
		c.Next()
	}
}

func oneShotGuard(oneShot bool, consumed *atomic.Bool, onDone func(), logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !oneShot {
			c.Next()
			return
		}
		if !consumed.CompareAndSwap(false, true) {
			httpx.Fail(c, logger, sandbox.Conflict("one_shot_consumed", "ephemeral executor has already handled its single operation"))
			c.Abort()
			return
		}
		defer func() {
			if onDone != nil {
				go onDone()
			}
		}()
		c.Next()
	}
}
