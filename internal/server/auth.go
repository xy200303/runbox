package server

import (
	"context"
	"strings"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/identity"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

const tokenKey = "runbox.token"

func caller(c *gin.Context) auth.Token { return c.MustGet(tokenKey).(auth.Token) }

func (s *Server) requireAuth(permission string) gin.HandlerFunc {
	return s.authorize(auth.Business, permission)
}

func (s *Server) authorize(purpose, permission string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var token auth.Token
		if s.cfg.AllowAnonymous && purpose == auth.Business {
			token = auth.Token{Grant: auth.Grant{Purpose: auth.Business, Permissions: []string{auth.Read, auth.Write, auth.Execute, auth.DeleteWorkspace, auth.Metrics}}}
		} else if purpose == auth.Admin && s.cfg.AdminUIEnabled && len(c.Request.Header.Values("Authorization")) == 0 {
			var err error
			token, _, _, err = s.session(c)
			if err != nil {
				s.fail(c, err)
				c.Abort()
				return
			}
		} else {
			raw, err := bearer(c)
			if err != nil {
				s.fail(c, err)
				c.Abort()
				return
			}
			if s.execVerifier != nil {
				h := c.Request.Header
				q := c.Request.URL.Query()
				if len(h.Values("X-Runbox-Identity"))+len(h.Values("X-Runbox-Namespace"))+len(h.Values("X-Runbox-Principal")) != 0 || q.Has("identity") || q.Has("namespace") || q.Has("identity_hash") {
					s.fail(c, sandbox.Forbidden("cannot override delegated identity"))
					c.Abort()
					return
				}
				var ctx context.Context
				ctx, token, _, err = s.execVerifier.Verify(c.Request.Context(), raw)
				if err == nil {
					ctx, cancel := context.WithDeadline(ctx, *token.ExpiresAt)
					defer cancel()
					c.Request = c.Request.WithContext(ctx)
				}
			} else if s.worker != nil {
				h := c.Request.Header
				q := c.Request.URL.Query()
				if len(h.Values("X-Runbox-Identity"))+len(h.Values("X-Runbox-Namespace"))+len(h.Values("X-Runbox-Principal")) != 0 || q.Has("identity") || q.Has("namespace") || q.Has("identity_hash") {
					s.fail(c, sandbox.Forbidden("cannot override delegated identity"))
					c.Abort()
					return
				}
				var ctx context.Context
				ctx, token, err = s.worker.Authorize(c.Request.Context(), raw)
				if err == nil {
					ctx, cancel := context.WithDeadline(ctx, *token.ExpiresAt)
					defer cancel()
					c.Request = c.Request.WithContext(ctx)
				}
			} else if s.localNode != nil && purpose == auth.Business && strings.Count(raw, ".") == 2 {
				h := c.Request.Header
				q := c.Request.URL.Query()
				if len(h.Values("X-Runbox-Identity"))+len(h.Values("X-Runbox-Namespace"))+len(h.Values("X-Runbox-Principal")) != 0 || q.Has("identity") || q.Has("namespace") || q.Has("identity_hash") {
					s.fail(c, sandbox.Forbidden("cannot override delegated identity"))
					c.Abort()
					return
				}
				var ctx context.Context
				ctx, token, err = s.localNode.Authorize(c.Request.Context(), raw)
				if err == nil {
					ctx, cancel := context.WithDeadline(ctx, *token.ExpiresAt)
					defer cancel()
					c.Request = c.Request.WithContext(ctx)
				}
			} else {
				token, err = s.tokens.Authenticate(raw, purpose)
			}
			if err != nil {
				s.fail(c, err)
				c.Abort()
				return
			}
		}
		if permission != "" && !token.Has(permission) {
			s.fail(c, sandbox.Forbidden("insufficient permissions"))
			c.Abort()
			return
		}
		c.Set(tokenKey, token)
		c.Next()
	}
}

// Never infer a global identity from malformed or ambiguous tenant headers.
func (s *Server) identity(c *gin.Context) (sandbox.Identity, error) {
	h := c.Request.Header
	ids := h.Values("X-Runbox-Identity")
	ns := h.Values("X-Runbox-Namespace")
	if subject, ok := identity.Verified(c.Request.Context()); ok {
		if len(ids)+len(ns)+len(h.Values("X-Runbox-Principal")) != 0 || !caller(c).Allows(subject.Namespace()) {
			return sandbox.Identity{}, sandbox.Forbidden("cannot override delegated identity")
		}
		return sandbox.Identity{Namespace: subject.Namespace()}, nil
	}
	if len(ids) != 1 || len(ns) > 1 || len(h.Values("X-Runbox-Principal")) != 0 {
		return sandbox.Identity{}, sandbox.BadRequest("expected one X-Runbox-Identity and optional X-Runbox-Namespace")
	}
	id := sandbox.NewIdentity(ids[0])
	if len(ns) == 1 {
		if ns[0] == "" {
			return sandbox.Identity{}, sandbox.BadRequest("empty namespace")
		}
		id.Namespace = ns[0]
	}
	if err := id.Validate(); err != nil {
		return sandbox.Identity{}, err
	}
	if !caller(c).Allows(id.Namespace) {
		return sandbox.Identity{}, sandbox.Forbidden("namespace is outside the granted scope")
	}
	return id, nil
}
