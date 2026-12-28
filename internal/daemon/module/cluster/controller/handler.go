// Package controller exposes cluster route resolution, worker heartbeats, migration imports, and Admin node management.
package controller

import (
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Handler struct {
	cfg            config.Config
	ctrl           *service.Controller
	access         *middleware.Access
	host           transfercontract.WorkspaceHost
	routesResolved *atomic.Int64
	monitorEvents  func(*gin.Context)
	streamSSE      func(c *gin.Context, event string, sample func() (any, error))
	log            *slog.Logger
}

func New(
	cfg config.Config,
	ctrl *service.Controller,
	access *middleware.Access,
	host transfercontract.WorkspaceHost,
	routesResolved *atomic.Int64,
	monitorEvents func(*gin.Context),
	streamSSE func(c *gin.Context, event string, sample func() (any, error)),
	logger *slog.Logger,
) *Handler {
	return &Handler{
		cfg:            cfg,
		ctrl:           ctrl,
		access:         access,
		host:           host,
		routesResolved: routesResolved,
		monitorEvents:  monitorEvents,
		streamSSE:      streamSSE,
		log:            logger,
	}
}

func (h *Handler) RegisterPublicRoutes(engine *gin.Engine) {
	if h.ctrl != nil {
		engine.POST("/v1/routes/resolve", h.access.RequireAuth(""), h.resolveRoute)
		engine.POST("/cluster/v1/nodes/join", h.joinNode)
		engine.GET("/cluster/v1/nodes/:id/shared", h.nodeShared)
		engine.POST("/cluster/v1/nodes/:id/heartbeat", h.nodeHeartbeat)
		engine.POST("/cluster/v1/nodes/:id/observations/:probe", h.nodeObservation)
		engine.PUT("/cluster/v1/workspaces/import", h.handleWorkspaceImport)
	} else if h.cfg.Role == config.Worker {
		engine.PUT("/cluster/v1/workspaces/import", h.handleWorkspaceImport)
	}
}

func (h *Handler) RegisterAdminRoutes(api *gin.RouterGroup) {
	if h.ctrl == nil {
		return
	}
	require := h.access.RequireAdmin
	api.GET("/events", require(""), func(c *gin.Context) {
		actor := middleware.Caller(c)
		if !actor.Has(authcontract.NodesRead) || c.Request.URL.RawQuery != "" {
			if !actor.Has(authcontract.Monitor) {
				httpx.Fail(c, h.log, sandbox.Forbidden("monitor permission required"))
				return
			}
			if h.monitorEvents != nil {
				h.monitorEvents(c)
			}
			return
		}
		if h.streamSSE != nil {
			h.streamSSE(c, "cluster", func() (any, error) {
				nodes, join, err := h.ctrl.NodesSnapshot(c.Request.Context())
				if err != nil {
					return nil, err
				}
				join.CanReveal = join.CanReveal && actor.Has(authcontract.JoinReveal)
				if nodes == nil {
					nodes = []sandbox.NodeStatus{}
				}
				return gin.H{"nodes": nodes, "join": join}, nil
			})
		}
	})
	api.GET("/cluster/join", require(authcontract.NodesRead), func(c *gin.Context) {
		info, err := h.ctrl.JoinConfig(c.Request.Context())
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		info.CanReveal = info.CanReveal && middleware.Caller(c).Has(authcontract.JoinReveal)
		httpx.WriteJSON(c, http.StatusOK, info)
	})
	api.PATCH("/cluster/join", require(authcontract.JoinConfigure), h.joinAction("configure"))
	api.POST("/cluster/join/reveal", require(authcontract.JoinReveal), h.joinAction("reveal"))
	api.POST("/cluster/join/rotate", require(authcontract.JoinRotate), h.joinAction("rotate"))
	api.GET("/nodes", require(authcontract.NodesRead), func(c *gin.Context) {
		rows, err := h.ctrl.Nodes(c.Request.Context())
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if rows == nil {
			rows = []sandbox.NodeStatus{}
		}
		httpx.WriteJSON(c, http.StatusOK, gin.H{"nodes": rows})
	})
	api.POST("/nodes/:id/approve", require(authcontract.NodesWrite), h.nodeAction("approve"))
	api.POST("/nodes/:id/drain", require(authcontract.NodesWrite), h.nodeAction("drain"))
	api.POST("/nodes/:id/resume", require(authcontract.NodesWrite), h.nodeAction("resume"))
	api.POST("/nodes/:id/migrate", require(authcontract.NodesWrite), func(c *gin.Context) {
		var input sandbox.WorkspaceMigration
		if c.Request.ContentLength != 0 {
			if err := httpx.DecodeStrictJSON(c, 64<<10, &input); err != nil {
				httpx.Fail(c, h.log, err)
				return
			}
		}
		out, err := h.ctrl.MigrateWorkspaces(c.Request.Context(), c.Param("id"), input, middleware.Caller(c).ID, httpx.RequestID(c))
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		httpx.WriteJSON(c, http.StatusOK, out)
	})
	api.DELETE("/nodes/:id", require(authcontract.NodesWrite), h.nodeAction("remove"))
}

func (h *Handler) joinAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var patch sandbox.JoinUpdate
		if action == "configure" {
			if err := httpx.DecodeStrictJSON(c, 64<<10, &patch); err != nil {
				httpx.Fail(c, h.log, err)
				return
			}
		}
		result, err := h.ctrl.ChangeJoin(c.Request.Context(), middleware.Caller(c).ID, httpx.RequestID(c), action, patch)
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		httpx.WriteJSON(c, http.StatusOK, result)
	}
}

func (h *Handler) nodeAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := h.ctrl.ChangeNode(c.Request.Context(), c.Param("id"), action, middleware.Caller(c).ID, httpx.RequestID(c)); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (h *Handler) handleWorkspaceImport(c *gin.Context) {
	raw, err := middleware.Bearer(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var move transfercontract.Migration
	switch {
	case h.access.Worker != nil:
		move, err = h.access.Worker.AuthorizeImport(c.Request.Context(), raw)
	case h.access.LocalNode != nil:
		move, err = h.access.LocalNode.AuthorizeImport(c.Request.Context(), raw)
	default:
		err = sandbox.Forbidden("workspace import requires a cluster host")
	}
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, h.cfg.MaxBatchBytes)
	n, err := h.host.ImportWorkspaceTar(c.Request.Context(), move, body)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"imported": true, "bytes": n})
}

func (h *Handler) joinNode(c *gin.Context) {
	raw, err := middleware.Bearer(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var input dto.Registration
	if err := httpx.DecodeStrictJSON(c, 64<<10, &input); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	out, err := h.ctrl.Join(c.Request.Context(), raw, input)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusCreated, out)
}

func (h *Handler) nodeObservation(c *gin.Context) {
	raw, err := middleware.Bearer(c)
	if err == nil {
		err = h.ctrl.ReceiveReport(c.Param("id"), c.Param("probe"), raw, func(r *dto.Report) error {
			return httpx.DecodeStrictJSON(c, 16<<20, r)
		})
	}
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, struct{}{})
}

func (h *Handler) nodeHeartbeat(c *gin.Context) {
	raw, err := middleware.Bearer(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var input dto.Heartbeat
	if err := httpx.DecodeStrictJSON(c, 256<<10, &input); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	out, err := h.ctrl.Heartbeat(c.Request.Context(), c.Param("id"), raw, input)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, out)
}

func (h *Handler) resolveRoute(c *gin.Context) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	var input sandbox.ResolveRequest
	if c.Request.ContentLength != 0 {
		if err := httpx.DecodeStrictJSON(c, 64<<10, &input); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
	}
	if hdr := strings.TrimSpace(c.GetHeader("X-Runbox-Isolation")); hdr != "" && input.Isolation == "" {
		input.Isolation = hdr
	}
	if sh := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Runbox-Stateless"))); (sh == "1" || sh == "true") && !input.Stateless {
		input.Stateless = true
	}
	route, err := h.ctrl.ResolveWithOptions(c.Request.Context(), middleware.Caller(c), id, input)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.routesResolved != nil {
		h.routesResolved.Add(1)
	}
	httpx.WriteJSON(c, http.StatusOK, route)
}

func (h *Handler) nodeShared(c *gin.Context) {
	raw, err := middleware.Bearer(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	manifest, body, err := h.ctrl.Shared(c.Request.Context(), c.Param("id"), raw, c.GetHeader("X-Runbox-Epoch"), c.Query("group"), c.Query("revision"), c.Query("file"))
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if body == nil {
		httpx.WriteJSON(c, http.StatusOK, manifest)
		return
	}
	defer body.Close()
	c.DataFromReader(http.StatusOK, -1, "application/octet-stream", body, nil)
}
