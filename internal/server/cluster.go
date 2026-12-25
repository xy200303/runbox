package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/node"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) BindController(db *store.Store, settings *settings.Service, ctrl *node.Controller) {
	s.state, s.policy, s.controller = db, settings, ctrl
}

func (s *Server) RegisterWorker(ctx context.Context, opts config.Config) (*node.Worker, error) {
	w, err := node.OpenWorker(ctx, s.runner, opts, s.features)
	if err != nil {
		return nil, err
	}
	if s.pool != nil {
		w.SetPool(s.pool)
	}
	s.worker = w
	return w, nil
}

func (s *Server) clusterAdmin(api *gin.RouterGroup) {
	require := func(p string) gin.HandlerFunc { return s.authorize(auth.Admin, p) }
	api.GET("/events", require(""), func(c *gin.Context) {
		if !caller(c).Has(auth.NodesRead) {
			if !caller(c).Has(auth.Monitor) {
				s.fail(c, sandbox.Forbidden("monitor permission required"))
				return
			}
			s.monitorEvents(c)
			return
		}
		s.events(c, "cluster", func() (any, error) {
			ctx := c.Request.Context()
			nodes, err := s.controller.Nodes(ctx)
			if err != nil {
				return nil, err
			}
			join, err := s.controller.JoinConfig(ctx)
			if err != nil {
				return nil, err
			}
			join.CanReveal = join.CanReveal && caller(c).Has(auth.JoinReveal)
			return gin.H{"nodes": nodes, "join": join}, nil
		})
	})
	api.GET("/cluster/join", require(auth.NodesRead), func(c *gin.Context) {
		info, err := s.controller.JoinConfig(c.Request.Context())
		if err != nil {
			s.fail(c, err)
			return
		}
		info.CanReveal = info.CanReveal && caller(c).Has(auth.JoinReveal)
		writeJSON(c, http.StatusOK, info)
	})
	api.PATCH("/cluster/join", require(auth.JoinConfigure), s.joinAction("configure"))
	api.POST("/cluster/join/reveal", require(auth.JoinReveal), s.joinAction("reveal"))
	api.POST("/cluster/join/rotate", require(auth.JoinRotate), s.joinAction("rotate"))
	api.GET("/nodes", require(auth.NodesRead), func(c *gin.Context) {
		rows, err := s.controller.Nodes(c.Request.Context())
		if err != nil {
			s.fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, gin.H{"nodes": rows})
	})
	api.POST("/nodes/:id/approve", require(auth.NodesWrite), s.nodeAction("approve"))
	api.POST("/nodes/:id/drain", require(auth.NodesWrite), s.nodeAction("drain"))
	api.POST("/nodes/:id/resume", require(auth.NodesWrite), s.nodeAction("resume"))
	api.POST("/nodes/:id/relocate", require(auth.NodesWrite), func(c *gin.Context) {
		var input sandbox.Relocation
		if err := decodeObject(c, &input); err != nil {
			s.fail(c, err)
			return
		}
		out, err := s.controller.Relocate(c.Request.Context(), c.Param("id"), input, caller(c).ID, requestID(c))
		if err != nil {
			s.fail(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		writeJSON(c, http.StatusOK, out)
	})
	api.POST("/nodes/:id/migrate", require(auth.NodesWrite), func(c *gin.Context) {
		var input sandbox.WorkspaceMigration
		if c.Request.ContentLength != 0 {
			if err := decodeObject(c, &input); err != nil {
				s.fail(c, err)
				return
			}
		}
		out, err := s.controller.MigrateWorkspaces(c.Request.Context(), c.Param("id"), input, caller(c).ID, requestID(c))
		if err != nil {
			s.fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, out)
	})
	api.DELETE("/nodes/:id", require(auth.NodesWrite), s.nodeAction("remove"))
}

func (s *Server) joinAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var patch sandbox.JoinUpdate
		if action == "configure" {
			if err := decodeObject(c, &patch); err != nil {
				s.fail(c, err)
				return
			}
		}
		result, err := s.controller.ChangeJoin(c.Request.Context(), caller(c).ID, requestID(c), action, patch)
		if err != nil {
			s.fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, result)
	}
}
func (s *Server) nodeAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		err := s.controller.ChangeNode(c.Request.Context(), c.Param("id"), action, caller(c).ID, requestID(c))
		if err != nil {
			s.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (s *Server) controllerEndpoints(engine *gin.Engine) {
	engine.POST("/v1/routes/resolve", s.requireAuth(""), s.resolveRoute)
	engine.POST("/cluster/v1/nodes/join", s.joinNode)
	engine.POST("/cluster/v1/nodes/:id/heartbeat", s.nodeHeartbeat)
	engine.POST("/cluster/v1/nodes/:id/observations/:probe", s.nodeObservation)
}

func (s *Server) controllerRoutes(engine *gin.Engine) {
	s.controllerEndpoints(engine)
	engine.NoRoute(func(c *gin.Context) { s.fail(c, sandbox.NotFound("not a controller endpoint")) })
}

func (s *Server) handleWorkspaceImport(c *gin.Context) {
	raw, err := bearer(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var subject, namespace string
	switch {
	case s.worker != nil:
		subject, namespace, err = s.worker.AuthorizeImport(raw)
	case s.localNode != nil:
		subject, namespace, err = s.localNode.AuthorizeImport(c.Request.Context(), raw)
	default:
		err = sandbox.Forbidden("workspace import requires a cluster host")
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxBatchBytes)
	n, err := s.runner.ImportWorkspaceTar(c.Request.Context(), subject, namespace, body)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, gin.H{"imported": true, "bytes": n})
}

func bearer(c *gin.Context) (string, error) {
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(c.Request.Header.Values("Authorization")) != 1 || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", sandbox.Unauthorized("expected a single bearer token")
	}
	return parts[1], nil
}

func (s *Server) joinNode(c *gin.Context) {
	raw, err := bearer(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var input node.Registration
	if err := decodeObject(c, &input); err != nil {
		s.fail(c, err)
		return
	}
	out, err := s.controller.Join(c.Request.Context(), raw, input)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusCreated, out)
}

func (s *Server) nodeObservation(c *gin.Context) {
	raw, err := bearer(c)
	if err == nil {
		err = s.controller.ReceiveReport(c.Param("id"), c.Param("probe"), raw, func(r *node.Report) error { return decodeLimited(c, r, 16<<20) })
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, struct{}{})
}

func (s *Server) nodeHeartbeat(c *gin.Context) {
	raw, err := bearer(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var input node.Heartbeat
	if err := decodeObject(c, &input); err != nil {
		s.fail(c, err)
		return
	}
	out, err := s.controller.Heartbeat(c.Request.Context(), c.Param("id"), raw, input)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, out)
}

func (s *Server) resolveRoute(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var input sandbox.ResolveRequest
	if c.Request.ContentLength != 0 {
		if err := decodeObject(c, &input); err != nil {
			s.fail(c, err)
			return
		}
	}
	if hdr := strings.TrimSpace(c.GetHeader("X-Runbox-Isolation")); hdr != "" && input.Isolation == "" {
		input.Isolation = hdr
	}
	if sh := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Runbox-Stateless"))); (sh == "1" || sh == "true") && !input.Stateless {
		input.Stateless = true
	}
	route, err := s.controller.ResolveWithOptions(c.Request.Context(), caller(c), id, input)
	if err != nil {
		s.fail(c, err)
		return
	}
	s.metrics.routesResolved.Add(1)
	writeJSON(c, http.StatusOK, route)
}
