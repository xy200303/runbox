package server

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/node"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) policyRoutes(api *gin.RouterGroup) {
	for _, path := range []string{"/policies/default", "/namespaces/:namespace/policy", "/identities/:hash/policy"} {
		api.GET(path, s.authorize(auth.Admin, ""), s.resourcePolicy)
		api.PATCH(path, s.authorize(auth.Admin, auth.Policies), s.resourcePolicy)
	}
}

func (s *Server) resourcePolicy(c *gin.Context) {
	actor := caller(c)
	if !actor.Has(auth.Monitor) && !actor.Has(auth.Policies) {
		s.fail(c, sandbox.Forbidden("policy access required"))
		return
	}
	if c.Request.URL.RawQuery != "" {
		s.fail(c, sandbox.BadRequest("unexpected policy query"))
		return
	}
	ctx := c.Request.Context()
	t := resource.Scope{Key: c.Param("hash"), Namespace: c.Param("namespace")}
	var owner node.Assignment
	var err error
	switch {
	case t.Key != "":
		if !sandbox.ValidKey(t.Key) {
			s.fail(c, sandbox.BadRequest("invalid identity hash"))
			return
		}
		if s.controller != nil {
			owner, err = s.controller.Owner(ctx, t.Key)
			t.Namespace = owner.Namespace
		} else {
			var row store.Identity
			row, err = s.state.Get(t.Key)
			if errors.Is(err, store.ErrNotFound) {
				err = sandbox.NotFound("identity not found")
			}
			if row.Namespace != nil {
				t.Namespace = *row.Namespace
			}
		}
		if err != nil {
			s.fail(c, err)
			return
		}
		if !actor.Allows(t.Namespace) {
			s.fail(c, sandbox.NotFound("identity not found"))
			return
		}
	case t.Namespace != "":
		if !sandbox.ValidNamespace(t.Namespace) {
			s.fail(c, sandbox.BadRequest("invalid namespace"))
			return
		}
		if !actor.Allows(t.Namespace) {
			s.fail(c, sandbox.Forbidden("namespace is outside the granted scope"))
			return
		}
	case len(actor.Namespaces) > 0:
		s.fail(c, sandbox.Forbidden("global policy requires an unrestricted token"))
		return
	}
	var available resource.Capabilities
	var invalidate settings.Invalidate
	if s.controller != nil {
		available, err = s.controller.ResourceCapabilities(ctx, t)
		if err != nil {
			s.fail(c, unavailable())
			return
		}
		invalidate = s.controller.Invalidate
	} else {
		available = s.runner.ResourceCapabilities()
	}
	var view sandbox.ResourcePolicy
	if c.Request.Method == http.MethodPatch {
		var patch sandbox.PolicyPatch
		if err := decodeObject(c, &patch); err != nil {
			s.fail(c, err)
			return
		}
		view, err = s.policy.UpdatePolicy(ctx, t, actor.ID, requestID(c), patch, available, invalidate)
		if err != nil {
			s.fail(c, err)
			return
		}
		if s.controller != nil {
			s.controller.NotifyWorkers()
		}
		if s.pool != nil {
			s.pool.PublishPolicy(ctx, t, view.Overrides)
		}
	} else {
		view = s.policy.Admission().Policy(t)
		view.KernelAvailable = available.Kernel
		view.NetworkAvailable = available.Network
		if available.Kernel && t.Key != "" {
			if s.controller != nil {
				view.Usage = s.controller.GroupUsage(ctx, owner)
			} else {
				view.Usage = s.runner.GroupUsage(t.Key)
			}
		}
	}
	writeJSON(c, http.StatusOK, view)
}
